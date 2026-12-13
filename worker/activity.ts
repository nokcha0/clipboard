import type { ActivityDevice, ActivityEvent, ActivityKind, ActivityVisit } from '../src/activity.ts';
import { activityDevice } from './activity-device.ts';

export type ActivityRecord = ActivityEvent & { deviceHash?: string; fingerprintHash?: string };

export const ACTIVITY_LIMIT = 200;
const SUCCESS_LIMIT = 50;
const RETENTION = 30 * 86_400_000;

export function activityVisit(request: Request, kind: ActivityKind): ActivityVisit & ActivityDevice {
  const ip = request.headers.get('CF-Connecting-IP') ?? '';
  const agent = (request.headers.get('User-Agent') ?? '').slice(0, 512);
  const browsers = [
    ['Edge', /(?:EdgA?|EdgiOS|Edge)\/(\d+)/i],
    ['Opera', /(?:OPR|Opera|OPiOS)\/(\d+)/i],
    ['Samsung Internet', /SamsungBrowser\/(\d+)/i],
    ['Firefox', /(?:Firefox|FxiOS)\/(\d+)/i],
    ['Chrome', /(?:Chrome|Chromium|CriOS)\/(\d+)/i],
    ['Safari', /Version\/(\d+).*Safari\//i],
  ] as const;
  const browser = browsers.map(([name, pattern]) => {
    const version = agent.match(pattern)?.[1];
    return version ? `${name} ${version.slice(0, 4)}` : '';
  }).find(Boolean) ?? '';
  const location = [request.cf?.city, request.cf?.region, request.cf?.country]
    .filter((value): value is string => typeof value === 'string' && value.length > 0)
    .map(value => value.slice(0, 64)).join(', ');
  const device = kind === 'logins' ? activityDevice(request.headers, agent) : {};
  return { ip: /^[a-f0-9:.]{3,45}$/i.test(ip) ? ip : '', browser, location, ...device };
}

export class ActivityLog {
  private readonly storage: DurableObjectStorage;
  private readonly sql: SqlStorage;

  constructor(storage: DurableObjectStorage) {
    this.storage = storage;
    this.sql = storage.sql;
    this.sql.exec(`CREATE TABLE IF NOT EXISTS activity (
      id INTEGER PRIMARY KEY,
      time INTEGER NOT NULL,
      event TEXT NOT NULL
    )`);
  }

  async append(event: ActivityRecord): Promise<void> {
    this.storage.transactionSync(() => {
      if (event.outcome === 'locked' || event.outcome === 'rate-limited') {
        const minute = Math.floor(event.time / 60_000) * 60_000;
        const match = this.sql.exec<{ id: number; time: number; event: string }>(
          `SELECT id, time, event FROM activity WHERE time >= ? AND time < ?
           AND json_extract(event, '$.outcome') = ? AND json_extract(event, '$.ip') = ?
           AND coalesce(json_extract(event, '$.deviceHash'), '') = ?
           AND coalesce(json_extract(event, '$.fingerprintHash'), '') = ? ORDER BY time DESC LIMIT 1`,
          minute, minute + 60_000, event.outcome, event.ip, event.deviceHash ?? '', event.fingerprintHash ?? '',
        ).toArray()[0];
        if (match) {
          const previous = JSON.parse(match.event) as typeof event;
          const latest = event.time >= match.time ? event : previous;
          this.sql.exec('UPDATE activity SET time = ?, event = ? WHERE id = ?',
            latest.time, JSON.stringify({ ...latest, repeats: (previous.repeats ?? 1) + 1 }), match.id);
          return;
        }
      }
      this.sql.exec('INSERT INTO activity(time, event) VALUES (?, ?)', event.time, JSON.stringify(event));
      const success = event.outcome === 'success' ? 1 : 0;
      this.sql.exec(
        `DELETE FROM activity WHERE id IN (
          SELECT id FROM activity WHERE coalesce(json_extract(event, '$.outcome') = 'success', 0) = ?
          ORDER BY time DESC, id DESC LIMIT -1 OFFSET ?
        )`, success, success ? SUCCESS_LIMIT : ACTIVITY_LIMIT,
      );
    });
    const alarm = await this.storage.getAlarm();
    const expires = event.time + RETENTION;
    if (alarm === null || expires < alarm) await this.storage.setAlarm(expires);
  }

  list(): ActivityRecord[] {
    return this.sql.exec<{ event: string }>(
      'SELECT event FROM activity WHERE time > ? ORDER BY time DESC, id DESC', Date.now() - RETENTION,
    ).toArray().map(({ event }) => JSON.parse(event) as ActivityRecord);
  }

  async purge(): Promise<void> {
    this.sql.exec('DELETE FROM activity WHERE time <= ?', Date.now() - RETENTION);
    const oldest = this.sql.exec<{ time: number | null }>('SELECT MIN(time) AS time FROM activity').one().time;
    if (oldest !== null) await this.storage.setAlarm(oldest + RETENTION);
  }
}

import type { ActivityEvent, ActivityVisit } from '../src/activity.ts';

export type ActivityRecord = ActivityEvent & { deviceHash?: string };

export const ACTIVITY_LIMIT = 200;
const RETENTION = 30 * 86_400_000;

export function activityVisit(request: Request): ActivityVisit {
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
  return { ip: /^[a-f0-9:.]{3,45}$/i.test(ip) ? ip : '', browser, location };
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
      this.sql.exec('INSERT INTO activity(time, event) VALUES (?, ?)', event.time, JSON.stringify(event));
      this.sql.exec('DELETE FROM activity WHERE id <= (SELECT id FROM activity ORDER BY id DESC LIMIT 1 OFFSET ?)', ACTIVITY_LIMIT);
    });
    const alarm = await this.storage.getAlarm();
    const expires = event.time + RETENTION;
    if (alarm === null || expires < alarm) await this.storage.setAlarm(expires);
  }

  list(): ActivityRecord[] {
    return this.sql.exec<{ event: string }>(
      'SELECT event FROM activity WHERE time > ? ORDER BY time DESC, id DESC LIMIT ?', Date.now() - RETENTION, ACTIVITY_LIMIT,
    ).toArray().map(({ event }) => JSON.parse(event) as ActivityRecord);
  }

  async purge(): Promise<void> {
    this.sql.exec('DELETE FROM activity WHERE time <= ?', Date.now() - RETENTION);
    const oldest = this.sql.exec<{ time: number | null }>('SELECT MIN(time) AS time FROM activity').one().time;
    if (oldest !== null) await this.storage.setAlarm(oldest + RETENTION);
  }
}

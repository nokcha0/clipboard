const WINDOW_MS = 60_000;
const SITE_LIMIT = 30;
const INACTIVITY_MS = 60 * 60_000;

export function pinNetwork(ip: string | null): string {
  if (!ip || !/^[a-f0-9:.]{3,45}$/i.test(ip)) return 'unknown';
  if (!ip.includes(':')) {
    const octets = ip.split('.');
    return octets.length === 4 && octets.every(octet => /^(0|[1-9]\d{0,2})$/.test(octet) && Number(octet) <= 255)
      ? ip : 'unknown';
  }

  // URL parsing canonicalizes compressed forms and embedded IPv4 addresses.
  let canonical: string;
  try {
    canonical = new URL(`http://[${ip}]/`).hostname.slice(1, -1);
  } catch {
    return 'unknown';
  }
  const [left, right] = canonical.split('::');
  const head = left ? left.split(':') : [];
  const tail = right ? right.split(':') : [];
  const words = [...head, ...Array<string>(8 - head.length - tail.length).fill('0'), ...tail];
  if (words.slice(0, 5).every(word => word === '0') && words[5] === 'ffff') {
    const [high, low] = words.slice(6).map(word => parseInt(word, 16));
    return [high >> 8, high & 255, low >> 8, low & 255].join('.');
  }
  return `${words.slice(0, 4).join(':')}::/64`;
}

type Attempt = { failures: number } | { retryAfter: number; outcome: 'locked' | 'rate-limited' };

interface PINStorage {
  sql: {
    exec<Row extends Record<string, string | number | null>>(query: string, ...values: (string | number)[]): {
      toArray(): Row[];
      one(): Row;
    };
  };
  transactionSync<T>(action: () => T): T;
}

export class PINLimits {
  private readonly sql: PINStorage['sql'];
  private readonly storage: PINStorage;

  constructor(storage: PINStorage) {
    this.storage = storage;
    this.sql = storage.sql;
    this.sql.exec('CREATE TABLE IF NOT EXISTS pin_networks (network TEXT PRIMARY KEY, failures INTEGER NOT NULL, until INTEGER NOT NULL, expires INTEGER NOT NULL)');
    this.sql.exec('CREATE INDEX IF NOT EXISTS pin_network_expiry ON pin_networks(expires)');
    this.sql.exec('CREATE TABLE IF NOT EXISTS pin_checks (checked_at INTEGER NOT NULL)');
  }

  reserve(network: string, now: number, recovery = false): Attempt {
    return this.storage.transactionSync(() => {
      const backoff = this.sql.exec<{ failures: number; until: number }>(
        'SELECT failures, until FROM pin_networks WHERE network = ? AND expires > ?', network, now,
      ).toArray()[0];
      if (backoff && backoff.until > now) {
        return { outcome: 'locked', retryAfter: Math.ceil((backoff.until - now) / 1000) };
      }
      const start = now - WINDOW_MS;
      const checks = this.sql.exec<{ total: number; oldest: number | null }>(
        'SELECT COUNT(*) AS total, MIN(checked_at) AS oldest FROM pin_checks WHERE checked_at > ?', start,
      ).one();
      if (!recovery && checks.total >= SITE_LIMIT && checks.oldest !== null) {
        return { outcome: 'rate-limited', retryAfter: Math.ceil((checks.oldest - start) / 1000) };
      }
      this.sql.exec('DELETE FROM pin_checks WHERE checked_at <= ?', start);
      this.sql.exec('DELETE FROM pin_networks WHERE expires <= ?', now);
      if (!recovery) this.sql.exec('INSERT INTO pin_checks (checked_at) VALUES (?)', now);
      return { failures: backoff?.failures ?? 0 };
    });
  }

  fail(network: string, previousFailures: number, now: number): number {
    const failures = Math.min(previousFailures + 1, 7);
    const retryAfter = failures < 2 ? 0 : Math.min(900, 30 * 2 ** (failures - 2));
    this.sql.exec(
      `INSERT INTO pin_networks (network, failures, until, expires) VALUES (?, ?, ?, ?)
       ON CONFLICT(network) DO UPDATE SET failures = excluded.failures, until = excluded.until, expires = excluded.expires`,
      network, failures, now + retryAfter * 1000, now + INACTIVITY_MS,
    );
    return retryAfter;
  }

  clear(network: string): void {
    this.sql.exec('DELETE FROM pin_networks WHERE network = ?', network);
  }
}

import assert from 'node:assert/strict';
import { DatabaseSync, type SQLInputValue } from 'node:sqlite';
import { test } from 'node:test';
import { PINLimits, pinNetwork } from '../worker/pin-limits.ts';

function limiter() {
  const database = new DatabaseSync(':memory:');
  const storage = {
    sql: {
      exec(query: string, ...values: SQLInputValue[]) {
        const rows = database.prepare(query).all(...values);
        return { toArray: () => rows, one: () => rows[0] };
      },
    },
    transactionSync<T>(callback: () => T): T {
      database.exec('BEGIN');
      try {
        const result = callback();
        database.exec('COMMIT');
        return result;
      } catch (error) {
        database.exec('ROLLBACK');
        throw error;
      }
    },
  };
  return new PINLimits(storage as unknown as ConstructorParameters<typeof PINLimits>[0]);
}

test('groups equivalent IP addresses and IPv6 addresses in the same /64', () => {
  assert.equal(pinNetwork('192.0.2.1'), '192.0.2.1');
  assert.equal(pinNetwork('::ffff:192.0.2.1'), '192.0.2.1');
  assert.equal(pinNetwork('2001:db8:abcd:12::1'), pinNetwork('2001:0db8:abcd:0012:1111:2222:3333:4444'));
  assert.notEqual(pinNetwork('2001:db8:abcd:12::1'), pinNetwork('2001:db8:abcd:13::1'));
  assert.equal(pinNetwork('192.0.2.1, 192.0.2.2'), 'unknown');
  assert.equal(pinNetwork('999.0.2.1'), 'unknown');
  assert.equal(pinNetwork(null), 'unknown');
});

test('escalating lockouts apply to one network and reset after success or inactivity', () => {
  const limits = limiter();
  let now = 100_000;
  for (const [failures, wait] of [0, 30, 60, 120, 240, 480, 900, 900].entries()) {
    const previous = Math.min(failures, 7);
    assert.deepEqual(limits.reserve('A', now), { failures: previous });
    assert.equal(limits.fail('A', previous, now), wait);
    if (wait > 0) {
      assert.deepEqual(limits.reserve('A', now), { outcome: 'locked', retryAfter: wait });
      assert.deepEqual(limits.reserve('B', now), { failures: 0 });
    }
    now += wait * 1000;
  }
  limits.fail('B', 0, now);
  limits.clear('A');
  assert.deepEqual(limits.reserve('A', now), { failures: 0 });
  assert.deepEqual(limits.reserve('B', now), { failures: 1 });
  assert.deepEqual(limits.reserve('B', now + 3_600_000), { failures: 0 });
});

test('the rolling site-wide limit counts PIN checks, not attempts already blocked by a network cooldown', () => {
  const limits = limiter();
  const now = 100_000;
  for (let i = 0; i < 2; i++) {
    assert.deepEqual(limits.reserve('A', now), { failures: i });
    limits.fail('A', i, now);
  }
  for (let i = 0; i < 50; i++) {
    assert.deepEqual(limits.reserve('A', now), { outcome: 'locked', retryAfter: 30 });
  }
  assert.deepEqual(limits.reserve('A', now, true), { outcome: 'locked', retryAfter: 30 });
  for (let i = 0; i < 28; i++) {
    const network = `network-${i}`;
    assert.deepEqual(limits.reserve(network, now + 10_000), { failures: 0 });
    limits.clear(network);
  }
  assert.deepEqual(limits.reserve('B', now + 59_999), { outcome: 'rate-limited', retryAfter: 1 });
  assert.deepEqual(limits.reserve('B', now + 59_999, true), { failures: 0 });
  assert.deepEqual(limits.reserve('B', now + 59_999), { outcome: 'rate-limited', retryAfter: 1 });
  assert.deepEqual(limits.reserve('B', now + 60_000), { failures: 0 });
  assert.deepEqual(limits.reserve('C', now + 60_000), { failures: 0 });
  assert.deepEqual(limits.reserve('D', now + 60_000), { outcome: 'rate-limited', retryAfter: 10 });
});

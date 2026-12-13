import assert from 'node:assert/strict';
import test from 'node:test';
import { loadStorageStatus, reportedR2Charges, storageAllowance } from '../worker/allowance.ts';

const standard = {
  ServiceFamilyName: 'R2',
  ServiceName: 'R2 Storage',
  ConsumedUnit: 'GB-months',
  BillingPeriodStart: '2026-12-09T00:00:00Z',
  ChargePeriodEnd: '2026-12-10T00:00:00Z',
  ConsumedQuantity: 1.5,
};

test('uses reported Standard storage for the current cycle and rounds conservatively', () => {
  assert.deepEqual(storageAllowance([
    standard,
    { ...standard, ConsumedQuantity: 2, ChargePeriodEnd: '2026-12-11T00:00:00Z' },
    { ...standard, ServiceName: 'R2 Infrequent Access - Storage', ConsumedQuantity: 25 },
    { ...standard, ServiceName: 'R2 Storage Class A Operations', ConsumedUnit: 'Count', ConsumedQuantity: 100 },
    { ...standard, BillingPeriodStart: '2026-11-09T00:00:00Z', ConsumedQuantity: 12 },
  ]), {
    remainingGBMonths: 6,
    periodStart: '2026-12-09T00:00:00.000Z',
    reportedThrough: '2026-12-11T00:00:00.000Z',
  });
  assert.equal(storageAllowance([{ ...standard, ConsumedQuantity: 11 }])?.remainingGBMonths, 0);
});

test('does not show a full allowance when Standard usage has not been reported', () => {
  assert.equal(storageAllowance([]), null);
  assert.equal(storageAllowance([{ ...standard, ConsumedQuantity: undefined }]), null);
  assert.equal(storageAllowance([
    standard,
    { ...standard, ServiceName: 'R2 Infrequent Access - Storage', BillingPeriodStart: '2027-01-09T00:00:00Z' },
  ]), null);
});

test('uses measured bucket bytes, not an allowance estimate, when billing is not configured', async () => {
  const cursors: (string | undefined)[] = [];
  const status = await loadStorageStatus({}, {
    async list({ cursor }) {
      cursors.push(cursor);
      return cursor
        ? { objects: [{ size: 30 }], truncated: false }
        : { objects: [{ size: 100 }, { size: 20 }], truncated: true, cursor: 'next' };
    },
  });
  assert.deepEqual(cursors, [undefined, 'next']);
  assert.deepEqual(status, { kind: 'bucket', storedBytes: 150, billing: 'not-configured', charges: null });
});

test('shows total R2 charges alongside live bucket bytes and storage allowance', async (t) => {
  const storage = { ...standard, BilledCost: 0, BillingCurrency: 'USD' };
  const operations = { ...storage, ServiceName: 'R2 Class B Operations', BilledCost: 0.36 };
  const unrelated = { ...storage, ServiceFamilyName: 'Workers', ServiceName: 'Workers Standard', BilledCost: 5 };
  const older = { ...storage, BillingPeriodStart: '2026-11-09T00:00:00Z', BilledCost: 10 };
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    success: true, result: [storage, operations, unrelated, older],
  }));
  const status = await loadStorageStatus({
    CF_BILLING_ACCOUNT_ID: 'a'.repeat(32),
    CF_BILLING_API_TOKEN: 'test',
  }, {
    async list() { return { objects: [{ size: 200 }], truncated: false }; },
  });
  assert.equal(status.kind, 'allowance');
  assert.equal(status.storedBytes, 200);
  assert.deepEqual(status.charges, {
    amount: 0.36, currency: 'USD', periodStart: '2026-12-09T00:00:00.000Z', reportedThrough: '2026-12-10T00:00:00.000Z',
  });
  assert.equal(reportedR2Charges([storage])?.amount, 0);
  assert.equal(reportedR2Charges([storage, { ...operations, BilledCost: undefined }]), null);
});

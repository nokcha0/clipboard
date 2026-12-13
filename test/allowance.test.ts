import assert from 'node:assert/strict';
import test from 'node:test';
import { storageAllowance } from '../worker/allowance.ts';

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

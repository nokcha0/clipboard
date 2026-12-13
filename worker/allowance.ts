export interface BillingEnv {
  CF_BILLING_ACCOUNT_ID?: string;
  CF_BILLING_API_TOKEN?: string;
}

interface StorageAllowance {
  remainingGBMonths: number;
  periodStart: string;
  reportedThrough: string;
}

type BillingIssue = 'not-configured' | 'invalid-account' | 'access-denied' | 'timed-out' |
  'invalid-response' | 'no-usage' | 'unavailable';

interface R2Charges {
  amount: number;
  currency: string;
  periodStart: string;
  reportedThrough: string;
}

type BillingStatus =
  | (StorageAllowance & { kind: 'allowance' })
  | { kind: 'bucket'; billing: BillingIssue };

export type StorageBilling = BillingStatus & { charges: R2Charges | null };
export type StorageStatus = StorageBilling & { storedBytes: number };

interface BucketListing {
  list(options: { cursor?: string }): Promise<{
    objects: { size: number }[];
    truncated: boolean;
    cursor?: string;
  }>;
}

interface BillingUsageRow {
  ServiceName?: string;
  ServiceFamilyName?: string;
  ChargeDescription?: string;
  ConsumedUnit?: string;
  ConsumedQuantity?: number;
  BillingPeriodStart?: string;
  ChargePeriodEnd?: string;
  BilledCost?: number;
  BillingCurrency?: string;
}

const FREE_STORAGE_GB_MONTHS = 10;

function currentR2Rows(rows: BillingUsageRow[]) {
  const r2 = rows.filter((row) => /\br2\b/i.test(`${row.ServiceFamilyName} ${row.ServiceName} ${row.ChargeDescription}`));
  const period = Math.max(...r2.map((row) => Date.parse(row.BillingPeriodStart ?? '')).filter(Number.isFinite));
  return { period, current: r2.filter((row) => Date.parse(row.BillingPeriodStart ?? '') === period) };
}

export function storageAllowance(rows: BillingUsageRow[]): StorageAllowance | null {
  const { period, current } = currentR2Rows(rows);
  const standardStorage = current.filter((row) => {
    const description = `${row.ServiceName} ${row.ChargeDescription}`;
    return /\bstorage\b/i.test(description)
      && !/\b(?:infrequent|ia|operations?)\b/i.test(description)
      && /^gb[- ]months?$/i.test(row.ConsumedUnit?.trim() ?? '');
  });

  if (!standardStorage.length) return null;
  let used = 0;
  let through = period;
  for (const row of standardStorage) {
    const quantity = row.ConsumedQuantity;
    const end = Date.parse(row.ChargePeriodEnd ?? '');
    if (typeof quantity !== 'number' || !Number.isFinite(quantity) || quantity < 0 || !(end > period)) return null;
    used += quantity;
    through = Math.max(through, end);
  }

  return {
    remainingGBMonths: Math.max(0, FREE_STORAGE_GB_MONTHS - Math.ceil(used)),
    periodStart: new Date(period).toISOString(),
    reportedThrough: new Date(through).toISOString(),
  };
}

export function reportedR2Charges(rows: BillingUsageRow[]): R2Charges | null {
  const { period, current } = currentR2Rows(rows);
  const currency = current[0]?.BillingCurrency;
  if (!currency || !/^[A-Z]{3}$/.test(currency)) return null;
  let amount = 0;
  let through = period;
  for (const row of current) {
    const cost = row.BilledCost;
    const end = Date.parse(row.ChargePeriodEnd ?? '');
    if (typeof cost !== 'number' || !Number.isFinite(cost) || row.BillingCurrency !== currency || !(end > period)) {
      return null;
    }
    amount += cost;
    through = Math.max(through, end);
  }
  if (!Number.isFinite(amount)) return null;
  return { amount, currency, periodStart: new Date(period).toISOString(), reportedThrough: new Date(through).toISOString() };
}

async function loadBillingRows(env: BillingEnv): Promise<BillingUsageRow[] | BillingIssue> {
  const account = env.CF_BILLING_ACCOUNT_ID?.trim();
  const token = env.CF_BILLING_API_TOKEN?.trim();
  if (!account || !token) return 'not-configured';
  if (!/^[a-f0-9]{32}$/i.test(account)) return 'invalid-account';

  const signal = AbortSignal.timeout(8000);
  try {
    const response = await fetch(`https://api.cloudflare.com/client/v4/accounts/${account}/billable-usage`, {
      headers: { Authorization: `Bearer ${token}` },
      signal,
      // Keep credentials on this host without requiring the fetch_redirect_error flag.
      redirect: 'manual',
    });
    if (response.status === 401 || response.status === 403) return 'access-denied';
    if (!response.ok) return 'unavailable';
    const data = await response.json() as { success?: boolean; result?: BillingUsageRow[] };
    if (data?.success !== true || !Array.isArray(data.result) ||
        data.result.some(row => !row || typeof row !== 'object' || Array.isArray(row))) return 'invalid-response';
    return data.result;
  } catch (error) {
    if (signal.aborted) return 'timed-out';
    if (error instanceof SyntaxError) return 'invalid-response';
    return 'unavailable';
  }
}

async function readBucketBytes(bucket: BucketListing): Promise<number> {
  let storedBytes = 0;
  let cursor: string | undefined;
  do {
    const page = await bucket.list({ cursor });
    for (const object of page.objects) storedBytes += object.size;
    cursor = page.truncated ? page.cursor : undefined;
  } while (cursor);
  return storedBytes;
}

export async function loadStorageBilling(env: BillingEnv): Promise<StorageBilling> {
  const rows = await loadBillingRows(env);
  if (typeof rows === 'string') return { kind: 'bucket', billing: rows, charges: null };
  const allowance = storageAllowance(rows);
  const charges = reportedR2Charges(rows);
  return allowance
    ? { kind: 'allowance', ...allowance, charges }
    : { kind: 'bucket', billing: 'no-usage', charges };
}

export async function loadStorageStatus(env: BillingEnv, bucket: BucketListing): Promise<StorageStatus> {
  const [billing, storedBytes] = await Promise.all([loadStorageBilling(env), readBucketBytes(bucket)]);
  return { ...billing, storedBytes };
}

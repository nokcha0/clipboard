export interface BillingEnv {
  CF_BILLING_ACCOUNT_ID?: string;
  CF_BILLING_API_TOKEN?: string;
}

export interface StorageAllowance {
  remainingGBMonths: number;
  periodStart: string;
  reportedThrough: string;
}

interface BillingUsageRow {
  ServiceName?: string;
  ServiceFamilyName?: string;
  ChargeDescription?: string;
  ConsumedUnit?: string;
  ConsumedQuantity?: number;
  BillingPeriodStart?: string;
  ChargePeriodEnd?: string;
}

const FREE_STORAGE_GB_MONTHS = 10;

export function storageAllowance(rows: BillingUsageRow[]): StorageAllowance | null {
  const r2 = rows.filter((row) => /\br2\b/i.test(`${row.ServiceFamilyName} ${row.ServiceName} ${row.ChargeDescription}`));
  const period = Math.max(...r2.map((row) => Date.parse(row.BillingPeriodStart ?? '')).filter(Number.isFinite));
  const standardStorage = r2.filter((row) => {
    const description = `${row.ServiceName} ${row.ChargeDescription}`;
    return Date.parse(row.BillingPeriodStart ?? '') === period
      && /\bstorage\b/i.test(description)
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

export async function loadStorageAllowance(env: BillingEnv): Promise<StorageAllowance | null> {
  const account = env.CF_BILLING_ACCOUNT_ID;
  const token = env.CF_BILLING_API_TOKEN;
  if (!account || !/^[a-f0-9]{32}$/i.test(account) || !token) return null;

  const response = await fetch(`https://api.cloudflare.com/client/v4/accounts/${account}/billable-usage`, {
    headers: { Authorization: `Bearer ${token}` },
    signal: AbortSignal.timeout(8000),
    redirect: 'error',
  });
  if (!response.ok) return null;
  const data = await response.json() as { success?: boolean; result?: BillingUsageRow[] };
  return data?.success && Array.isArray(data.result) ? storageAllowance(data.result) : null;
}

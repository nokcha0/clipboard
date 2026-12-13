export type Tier = '1d' | '7d' | '30d' | 'never';
export const TIER_PATTERN = '(1d|7d|30d|never)';
export const ITEM_ID_PATTERN = '([a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})';

export const PART_BYTES = 16 * 1024 * 1024;
export const MAX_PART = 16;
export const RETENTION_DAYS: Readonly<Record<Exclude<Tier, 'never'>, number>> = Object.freeze({
  '1d': 1,
  '7d': 7,
  '30d': 30,
});

export type ActivityKind = 'logins' | 'shares';
export type LoginOutcome = 'success' | 'incorrect' | 'locked' | 'rate-limited' | 'invalid' | 'error';

export interface ActivityVisit {
  ip: string;
  browser: string;
  location: string;
}

export interface ActivityDevice {
  os?: string;
  deviceType?: 'desktop' | 'phone' | 'tablet';
}

export type ActivityEvent = ActivityVisit & { time: number } & (
  (ActivityDevice & { outcome: LoginOutcome; repeats?: number; item?: never; thisDevice?: boolean | null; deviceGroup?: string | null; fingerprintGroup?: string | null }) |
  { item: string; outcome?: never; thisDevice?: never; deviceGroup?: never; fingerprintGroup?: never }
);

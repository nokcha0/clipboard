export type ActivityKind = 'logins' | 'shares';
export type LoginOutcome = 'success' | 'incorrect' | 'locked' | 'rate-limited' | 'invalid' | 'error';

export interface ActivityVisit {
  ip: string;
  browser: string;
  location: string;
}

export type ActivityEvent = ActivityVisit & { time: number } & (
  { outcome: LoginOutcome; item?: never; thisDevice?: boolean | null } | { item: string; outcome?: never; thisDevice?: never }
);

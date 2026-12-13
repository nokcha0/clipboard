export type ActivityKind = 'logins' | 'shares';
export type LoginOutcome = 'success' | 'incorrect' | 'locked' | 'invalid' | 'error';

export interface ActivityVisit {
  ip: string;
  browser: string;
  location: string;
}

export type ActivityEvent = ActivityVisit & { time: number } & (
  { outcome: LoginOutcome; item?: never } | { item: string; outcome?: never }
);

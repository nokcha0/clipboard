import type { ActivityDevice } from '../src/activity.ts';

export function activityDevice(headers: Headers, agent: string): ActivityDevice {
  const platform = headers.get('Sec-CH-UA-Platform');
  const mobile = headers.get('Sec-CH-UA-Mobile') === '?1' || /\bMobile\b/i.test(agent);

  // Some iPad agents ask for desktop sites but still include a Mobile token.
  if (/\biPad\b/i.test(agent) || (/\bMacintosh\b/i.test(agent) && mobile)) return { os: 'iPadOS', deviceType: 'tablet' };
  if (/\biPhone\b/i.test(agent)) return { os: 'iOS', deviceType: 'phone' };
  if (/\bWindows Phone\b/i.test(agent)) return { os: 'Windows Phone', deviceType: 'phone' };
  if (platform === '"Android"' || /\bAndroid\b/i.test(agent)) {
    if (/\b(?:Android TV|GoogleTV|Smart[- ]?TV|AFT\w*)\b/i.test(agent)) return { os: 'Android' };
    return { os: 'Android', deviceType: mobile ? 'phone' : 'tablet' };
  }
  if (platform === '"iOS"' || /\biPod\b/i.test(agent)) return { os: 'iOS' };
  if (platform === '"Chrome OS"' || /\bCrOS\b/i.test(agent)) return { os: 'ChromeOS', deviceType: 'desktop' };
  if (platform === '"Windows"' || /\bWindows\b/i.test(agent)) return { os: 'Windows', deviceType: 'desktop' };
  if (platform === '"macOS"' || /\b(?:Macintosh|Mac OS X)\b/i.test(agent)) return { os: 'macOS', deviceType: 'desktop' };
  if (platform === '"Linux"' || /\bLinux\b/i.test(agent)) return { os: 'Linux', deviceType: mobile ? undefined : 'desktop' };
  return {};
}

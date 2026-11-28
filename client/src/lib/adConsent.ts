import { useSyncExternalStore } from "react";

// One shared choice for every page, kept in this browser only.
// "accepted": ad requests may carry the visitor's IP address and user agent.
// "declined" or no choice yet: they carry neither.
export type AdConsent = "accepted" | "declined" | null;

export const AD_CONSENT_KEY = "e2ee.ads.consent";

const listeners = new Set<() => void>();

export function getAdConsent(): AdConsent {
  try {
    const value = window.localStorage.getItem(AD_CONSENT_KEY);
    return value === "accepted" || value === "declined" ? value : null;
  } catch {
    return null;
  }
}

export function setAdConsent(value: Exclude<AdConsent, null>): void {
  try {
    window.localStorage.setItem(AD_CONSENT_KEY, value);
  } catch {
    // Storage unavailable: the choice only lasts until the next page load.
  }
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useAdConsent(): AdConsent {
  return useSyncExternalStore(subscribe, getAdConsent, () => null);
}

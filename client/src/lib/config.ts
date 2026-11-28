// Public client-side settings. Override at build time via Vite env vars
// (e.g. `VITE_DONATE_URL=... npm run build`).
const DEFAULT_DONATE_URL = "https://donate.stripe.com/8x214g0wr4bWe1RcXZ9R600";

export const donateUrl: string =
  import.meta.env.VITE_DONATE_URL || DEFAULT_DONATE_URL;

export const CONTACT_URL = "https://github.com/HrrrXppp/e2eetext/issues";

export const HELP_EMAIL = "help@e2eetext.com";
export const MARKETING_EMAIL = "marketing@e2eetext.com";

// Ads are off unless the client is built with `VITE_ADS_ENABLED=true`. The
// server also has its own switch (`ads.enabled` in config.json); with ads on
// here and off there, visitors only see the house ad.
export const adsEnabled: boolean = import.meta.env.VITE_ADS_ENABLED === "true";

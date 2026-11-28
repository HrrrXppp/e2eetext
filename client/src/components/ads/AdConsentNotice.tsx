import { useState } from "react";
import { setAdConsent, useAdConsent } from "@/lib/adConsent";
import { adsEnabled } from "@/lib/config";

// Shown once per browser on every page while ads are on. Ads are contextual
// and cookie-less, so this is a choice about one thing: whether the ad network
// also gets your IP address and browser name for fraud filtering.
export function AdConsentNotice() {
  const consent = useAdConsent();
  const [why, setWhy] = useState(false);

  if (!adsEnabled || consent !== null) {
    return null;
  }

  return (
    <section className="ad-consent" aria-label="Advertising choice">
      <p className="ad-consent__text">
        E2EE Text shows privacy-friendly ads. They use no cookies and never receive your chats,
        messages or account details. May we pass your IP address and browser name to the ad network
        for better ads and fraud filtering?{" "}
        <button
          type="button"
          className="ad-consent__link"
          onClick={() => setWhy((open) => !open)}
          aria-expanded={why}
        >
          Why this ad?
        </button>
      </p>
      {why ? (
        <p className="ad-consent__why">
          Ads are chosen only from the page type (privacy, encryption, security), never from you.
          If you decline, the request carries neither your IP address nor your browser name.
        </p>
      ) : null}
      <div className="ad-consent__actions">
        <button type="button" className="ad-consent__button" onClick={() => setAdConsent("accepted")}>
          Accept
        </button>
        <button
          type="button"
          className="ad-consent__button ad-consent__button--secondary"
          onClick={() => setAdConsent("declined")}
        >
          Decline
        </button>
      </div>
    </section>
  );
}

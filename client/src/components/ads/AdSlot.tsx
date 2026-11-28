import { useEffect, useRef, useState } from "react";
import { useAdConsent } from "@/lib/adConsent";
import { adsEnabled, donateUrl } from "@/lib/config";

export type AdPlacement = "chat-empty" | "chat-sidebar" | "page-bottom" | "page-inline";

type Ad = {
  text: string;
  link: string;
  image?: string;
  view_url?: string;
  label: string;
};

const MOBILE_QUERY = "(max-width: 639px)";

function useMatchesMedia(query: string | null): boolean {
  const [matches, setMatches] = useState(() =>
    query === null ? true : typeof window.matchMedia === "function" && window.matchMedia(query).matches,
  );
  useEffect(() => {
    if (query === null || typeof window.matchMedia !== "function") {
      return;
    }
    const media = window.matchMedia(query);
    const update = () => setMatches(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, [query]);
  return matches;
}

// One ad card. The server (GET /api/ads/slot) picks the ad; this component
// only renders it as plain elements. No third-party script runs here. When
// the server has no ad (not configured, no fill, error) the house ad shows.
// Sends no chat, user or message data: only the fixed placement name and the
// visitor's own consent flag.
export function AdSlot({
  placement,
  mobileOnly = false,
}: {
  placement: AdPlacement;
  mobileOnly?: boolean;
}) {
  const consent = useAdConsent();
  const accepted = consent === "accepted";
  const visible = useMatchesMedia(mobileOnly ? MOBILE_QUERY : null);
  const [ad, setAd] = useState<Ad | null>(null);
  const [viewed, setViewed] = useState(false);
  const cardRef = useRef<HTMLElement | null>(null);
  const active = adsEnabled && visible;

  useEffect(() => {
    if (!active) {
      return;
    }
    const controller = new AbortController();
    const params = new URLSearchParams({ placement });
    if (accepted) {
      params.set("consent", "1");
    }
    fetch(`/api/ads/slot?${params}`, { signal: controller.signal, credentials: "omit" })
      .then(async (response) => (response.status === 200 ? ((await response.json()) as Ad) : null))
      .then((next) => {
        setAd(next && typeof next.text === "string" && typeof next.link === "string" ? next : null);
        setViewed(false);
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setAd(null);
        }
      });
    return () => controller.abort();
  }, [active, placement, accepted]);

  const viewUrl = ad?.view_url;
  useEffect(() => {
    if (!viewUrl || viewed) {
      return;
    }
    const node = cardRef.current;
    if (!node || typeof IntersectionObserver === "undefined") {
      setViewed(true);
      return;
    }
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) {
        setViewed(true);
        observer.disconnect();
      }
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [viewUrl, viewed]);

  if (!active) {
    return null;
  }

  const compact = placement === "chat-sidebar";
  return (
    <aside
      ref={cardRef}
      className={`ad-slot ad-slot--${placement}`}
      aria-label="Advertisement"
      data-testid={`ad-slot-${placement}`}
    >
      <span className="ad-slot__label">Advertisement</span>
      {ad ? (
        <>
          {ad.image && !compact ? <img className="ad-slot__image" src={ad.image} alt="" /> : null}
          <a className="ad-slot__text" href={ad.link} target="_blank" rel="sponsored noopener noreferrer">
            {ad.text}
          </a>
          {viewed && viewUrl ? (
            <img className="ad-slot__pixel" src={viewUrl} alt="" width={1} height={1} />
          ) : null}
        </>
      ) : (
        <a className="ad-slot__text" href={donateUrl} target="_blank" rel="noopener noreferrer">
          E2EE Text is free and private. Support it with a donation.
        </a>
      )}
    </aside>
  );
}

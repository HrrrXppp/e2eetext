import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const config = vi.hoisted(() => ({ adsEnabled: true, donateUrl: "https://donate.example/x" }));
vi.mock("@/lib/config", () => config);

import { AdConsentNotice } from "@/components/ads/AdConsentNotice";
import { AdSlot } from "@/components/ads/AdSlot";
import { AD_CONSENT_KEY } from "@/lib/adConsent";

const ad = {
  text: "Secure hosting",
  link: "https://ads.example/c",
  view_url: "https://ads.example/v",
  label: "Advertisement",
};

function mockFetch(response: Response | Error) {
  const fn = vi.fn(async (_url: string, _init?: RequestInit) => {
    if (response instanceof Error) {
      throw response;
    }
    return response;
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

beforeEach(() => {
  config.adsEnabled = true;
  window.localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("AdSlot", () => {
  it("renders nothing and does not fetch while ads are disabled", () => {
    config.adsEnabled = false;
    const fetchMock = mockFetch(new Response(null, { status: 204 }));
    const { container } = render(<AdSlot placement="chat-empty" />);
    expect(container).toBeEmptyDOMElement();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("shows the network ad as a sponsored link and fires the view URL", async () => {
    class VisibleObserver {
      constructor(private callback: IntersectionObserverCallback) {}
      observe() {
        this.callback([{ isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
      }
      disconnect() {}
    }
    vi.stubGlobal("IntersectionObserver", VisibleObserver);
    const fetchMock = mockFetch(new Response(JSON.stringify(ad), { status: 200 }));
    const { container } = render(<AdSlot placement="page-bottom" />);

    const link = await screen.findByRole("link", { name: "Secure hosting" });
    expect(link).toHaveAttribute("href", ad.link);
    expect(link).toHaveAttribute("rel", "sponsored noopener noreferrer");
    expect(link).toHaveAttribute("target", "_blank");
    expect(screen.getByText("Advertisement", { selector: ".ad-slot__label" })).toBeInTheDocument();
    await waitFor(() => expect(container.querySelector(`img[src="${ad.view_url}"]`)).not.toBeNull());
    expect(fetchMock).toHaveBeenCalledWith("/api/ads/slot?placement=page-bottom", expect.objectContaining({ credentials: "omit" }));
  });

  it("falls back to the house ad on 204 and on network errors", async () => {
    mockFetch(new Response(null, { status: 204 }));
    const first = render(<AdSlot placement="page-bottom" />);
    expect(await screen.findByRole("link", { name: /Support it with a donation/ })).toHaveAttribute("href", config.donateUrl);
    first.unmount();

    mockFetch(new Error("offline"));
    render(<AdSlot placement="page-bottom" />);
    expect(await screen.findByRole("link", { name: /Support it with a donation/ })).toBeInTheDocument();
  });

  it("sends consent=1 only after the visitor accepts", async () => {
    const fetchMock = mockFetch(new Response(null, { status: 204 }));
    render(
      <>
        <AdConsentNotice />
        <AdSlot placement="chat-empty" />
      </>,
    );
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/ads/slot?placement=chat-empty");

    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(fetchMock.mock.calls[1]?.[0]).toBe("/api/ads/slot?placement=chat-empty&consent=1");
    expect(window.localStorage.getItem(AD_CONSENT_KEY)).toBe("accepted");
    expect(screen.queryByRole("region", { name: "Advertising choice" })).toBeNull();
  });

  it("only shows the sidebar slot on mobile widths", () => {
    const fetchMock = mockFetch(new Response(null, { status: 204 }));
    const matchMedia = vi.fn(() => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }));
    vi.stubGlobal("matchMedia", matchMedia);
    window.matchMedia = matchMedia as unknown as typeof window.matchMedia;
    const { container } = render(<AdSlot placement="chat-sidebar" mobileOnly />);
    expect(container).toBeEmptyDOMElement();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});

describe("AdConsentNotice", () => {
  it("shows once, remembers a decline, and explains the targeting", async () => {
    const { unmount } = render(<AdConsentNotice />);
    fireEvent.click(screen.getByRole("button", { name: "Why this ad?" }));
    expect(screen.getByText(/never from you/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Decline" }));
    expect(window.localStorage.getItem(AD_CONSENT_KEY)).toBe("declined");
    unmount();

    render(<AdConsentNotice />);
    expect(screen.queryByRole("button", { name: "Accept" })).toBeNull();
  });

  it("renders nothing while ads are disabled", () => {
    config.adsEnabled = false;
    const { container } = render(<AdConsentNotice />);
    expect(container).toBeEmptyDOMElement();
  });
});

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChatSettingsDialog } from "@/components/chat/ChatSettingsDialog";
import type { Chat, ChatMember } from "@/lib/chats";

const indexCss = readFileSync(resolve(dirname(fileURLToPath(import.meta.url)), "../../styles/index.css"), "utf8");

const getChatMembers = vi.fn();
const removeMember = vi.fn();
const leaveChat = vi.fn();
const addMembers = vi.fn();
const prepareAddMembers = vi.fn();
const searchUsers = vi.fn();

vi.mock("@/lib/chats", () => ({
  getChatMembers: (...args: unknown[]) => getChatMembers(...args),
  removeMember: (...args: unknown[]) => removeMember(...args),
  leaveChat: (...args: unknown[]) => leaveChat(...args),
  addMembers: (...args: unknown[]) => addMembers(...args),
}));

vi.mock("@/lib/e2ee/session", () => ({
  prepareAddMembers: (...args: unknown[]) => prepareAddMembers(...args),
}));

vi.mock("@/lib/users", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/users")>()),
  searchUsers: (...args: unknown[]) => searchUsers(...args),
}));

const chat: Chat = {
  id: "node/chat-1",
  name: "General",
  disappearAfterMinutes: 86400,
  createdAt: "2026-06-11T12:00:00.000Z",
  updatedAt: "2026-06-11T12:00:00.000Z",
  isAdmin: true,
};

function member(id: string, name: string, isAdmin = false): ChatMember {
  return {
    id,
    name,
    isAdmin,
    oidcProviderId: "node/provider",
    subject: `sub-${id}`,
    createdAt: "2026-06-11T12:00:00.000Z",
    updatedAt: "2026-06-11T12:00:00.000Z",
  };
}

const alice = member("node/alice", "Alice", true);
const bob = member("node/bob", "Bob");

describe("ChatSettingsDialog", () => {
  beforeEach(() => {
    getChatMembers.mockReset();
    removeMember.mockReset();
    leaveChat.mockReset();
    addMembers.mockReset();
    prepareAddMembers.mockReset();
    searchUsers.mockReset();
    getChatMembers.mockResolvedValue([alice, bob]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("lists members and offers Remove only for other members when admin", async () => {
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);

    expect(await screen.findByText("Bob")).toBeInTheDocument();
    expect(getChatMembers).toHaveBeenCalledWith("node/chat-1");
    expect(screen.getByRole("button", { name: "Remove Bob" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove Alice" })).not.toBeInTheDocument();
  });

  it("hides Remove buttons for non-admins", async () => {
    render(
      <ChatSettingsDialog
        chat={{ ...chat, isAdmin: false }}
        currentUserId="node/bob"
        onClose={vi.fn()} onLeft={vi.fn()}
      />,
    );

    expect(await screen.findByText("Alice")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Remove/ })).not.toBeInTheDocument();
  });

  it("removes a member after confirmation", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    removeMember.mockResolvedValue(undefined);
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);

    fireEvent.click(await screen.findByRole("button", { name: "Remove Bob" }));

    await waitFor(() => {
      expect(removeMember).toHaveBeenCalledWith("node/chat-1", "node/bob");
    });
    await waitFor(() => {
      expect(screen.queryByText("Bob")).not.toBeInTheDocument();
    });
  });

  it("does nothing when the confirmation is declined", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(false);
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);

    fireEvent.click(await screen.findByRole("button", { name: "Remove Bob" }));

    expect(removeMember).not.toHaveBeenCalled();
    expect(screen.getByText("Bob")).toBeInTheDocument();
  });

  it("shows an error when removal fails and keeps the member", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    removeMember.mockRejectedValue(new Error("failed"));
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);

    fireEvent.click(await screen.findByRole("button", { name: "Remove Bob" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not remove member. Try again.");
    expect(screen.getByText("Bob")).toBeInTheDocument();
  });

  it("leaves the chat after confirmation and tells the parent", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    leaveChat.mockResolvedValue(undefined);
    const onLeft = vi.fn();
    render(<ChatSettingsDialog chat={{ ...chat, isAdmin: false }} currentUserId="node/bob" onClose={vi.fn()} onLeft={onLeft} />);

    fireEvent.click(await screen.findByRole("button", { name: "Leave chat" }));

    await waitFor(() => {
      expect(leaveChat).toHaveBeenCalledWith("node/chat-1");
    });
    expect(onLeft).toHaveBeenCalledWith("node/chat-1");
  });

  it("does not leave when the confirmation is declined", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(false);
    const onLeft = vi.fn();
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={onLeft} />);

    fireEvent.click(await screen.findByRole("button", { name: "Leave chat" }));

    expect(leaveChat).not.toHaveBeenCalled();
    expect(onLeft).not.toHaveBeenCalled();
  });

  it("surfaces the last-admin error and keeps the members list open", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    leaveChat.mockRejectedValue(
      new Error("you are the last admin of this chat; promote another member to admin before leaving"),
    );
    const onLeft = vi.fn();
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={onLeft} />);

    fireEvent.click(await screen.findByRole("button", { name: "Leave chat" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Could not leave chat: you are the last admin of this chat; promote another member to admin before leaving.",
    );
    expect(onLeft).not.toHaveBeenCalled();
    expect(screen.getByText("Bob")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Leave chat" })).toBeEnabled();
  });

  it("shows a generic error when leaving fails", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    leaveChat.mockRejectedValue(new Error("failed to leave chat"));
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);

    fireEvent.click(await screen.findByRole("button", { name: "Leave chat" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not leave chat. Try again.");
  });

  it("shows an error when members cannot be loaded", async () => {
    getChatMembers.mockRejectedValue(new Error("failed"));
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load chat members");
  });

  it("closes on escape", async () => {
    const onClose = vi.fn();
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={onClose} onLeft={vi.fn()} />);
    await screen.findByText("Bob");

    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalled();
  });

  it("hides Add members for non-admins", async () => {
    render(
      <ChatSettingsDialog chat={{ ...chat, isAdmin: false }} currentUserId="node/bob" onClose={vi.fn()} onLeft={vi.fn()} />,
    );
    await screen.findByText("Alice");
    expect(screen.queryByRole("button", { name: "Add members" })).not.toBeInTheDocument();
  });

  async function selectUser(name: string) {
    fireEvent.click(await screen.findByRole("button", { name: "Add members" }));
    fireEvent.change(screen.getByLabelText(/Search/i), { target: { value: name } });
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    const row = (await screen.findByText(name)).closest("li") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Add" }));
  }

  it("adds several selected users with a single request and refreshes the member list", async () => {
    const carol = member("node/carol", "Carol");
    const dave = member("node/dave", "Dave");
    searchUsers.mockImplementation(async (query: string) =>
      [alice, bob, carol, dave].filter((user) => user.name === query),
    );
    prepareAddMembers.mockResolvedValue({ keyId: "k2", wraps: [{ userId: "node/carol", wrap: {} }] });
    addMembers.mockResolvedValue(undefined);
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);
    await screen.findByText("Bob");

    await selectUser("Carol");
    await selectUser("Dave");
    getChatMembers.mockResolvedValue([alice, bob, carol, dave]);
    fireEvent.click(screen.getByRole("button", { name: "Add 2 members" }));

    await waitFor(() => {
      expect(addMembers).toHaveBeenCalledTimes(1);
    });
    expect(prepareAddMembers).toHaveBeenCalledWith("node/alice", "node/chat-1", ["node/carol", "node/dave"]);
    expect(addMembers).toHaveBeenCalledWith(
      "node/chat-1",
      ["node/carol", "node/dave"],
      "k2",
      [{ userId: "node/carol", wrap: {} }],
    );
    expect(await screen.findByText("Dave")).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Chat members" })).toHaveTextContent("Carol");
    expect(screen.queryByRole("button", { name: "Add 2 members" })).not.toBeInTheDocument();
  });

  it("lays the Add members controls out in a spaced column container", async () => {
    const carol = member("node/carol", "Carol");
    searchUsers.mockResolvedValue([carol]);
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);
    await screen.findByText("Bob");
    await selectUser("Carol");

    const addMembers = screen.getByRole("button", { name: "Add members" });
    const confirm = screen.getByRole("button", { name: "Add 1 member" });
    const container = addMembers.parentElement as HTMLElement;
    expect(container).toHaveClass("chat-settings__add");
    expect(confirm.parentElement).toBe(container);
    expect(screen.getByRole("list", { name: "Members to add" }).parentElement).toBe(container);
    const membersList = screen.getByRole("list", { name: "Chat members" });
    expect(container.contains(membersList)).toBe(false);

    const rule = /\.chat-settings__add\s*\{([^}]*)\}/.exec(indexCss);
    expect(rule?.[1]).toMatch(/display:\s*flex/);
    expect(rule?.[1]).toMatch(/flex-direction:\s*column/);
    expect(rule?.[1]).toMatch(/gap:\s*[\d.]+rem/);
    expect(rule?.[1]).toMatch(/margin-top:\s*[\d.]+rem/);
  });

  it("truncates a long pending member name instead of overflowing the dialog", async () => {
    const longName = "Bartholomew ".repeat(12).trim();
    const longUser = member("node/long", longName);
    searchUsers.mockResolvedValue([longUser]);
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);
    await screen.findByText("Bob");
    fireEvent.click(await screen.findByRole("button", { name: "Add members" }));
    fireEvent.change(screen.getByLabelText(/Search/i), {
      target: { value: "Bart" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    const row = (await screen.findByText(longName)).closest("li") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Add" }));

    const pendingList = await screen.findByRole("list", {
      name: "Members to add",
    });
    const label = within(pendingList).getByText(longName);
    expect(label).toHaveClass("chat-settings__pending-label");
    expect(label).toHaveAttribute("title", longName);
    expect(
      within(pendingList).getByRole("button", {
        name: `Do not add ${longName}`,
      }),
    ).toBeInTheDocument();

    const rule = /\.chat-settings__pending-label\s*\{([^}]*)\}/.exec(indexCss);
    expect(rule?.[1]).toMatch(/overflow:\s*hidden/);
    expect(rule?.[1]).toMatch(/text-overflow:\s*ellipsis/);
    expect(rule?.[1]).toMatch(/white-space:\s*nowrap/);
    expect(rule?.[1]).toMatch(/min-width:\s*0/);
  });

  it("excludes current members from the search and shows an error when adding fails", async () => {
    const carol = member("node/carol", "Carol");
    searchUsers.mockResolvedValue([bob, carol]);
    prepareAddMembers.mockRejectedValue(new Error("identity key not found for node/carol"));
    render(<ChatSettingsDialog chat={chat} currentUserId="node/alice" onClose={vi.fn()} onLeft={vi.fn()} />);
    await screen.findByText("Bob");

    fireEvent.click(screen.getByRole("button", { name: "Add members" }));
    fireEvent.change(screen.getByLabelText(/Search/i), { target: { value: "Carol" } });
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    const results = await screen.findByRole("list", { name: "Search results" });
    expect(within(results).queryByText("Bob")).not.toBeInTheDocument();
    fireEvent.click(within(results).getByRole("button", { name: "Add" }));
    fireEvent.click(screen.getByRole("button", { name: "Add 1 member" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("identity key not found for node/carol");
    expect(addMembers).not.toHaveBeenCalled();
  });
});

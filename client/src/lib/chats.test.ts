import { afterEach, describe, expect, it, vi } from "vitest";
import { addMembers, createChat, fetchChats, formatChatUpdatedAt, getChatMembers, leaveChat, removeMember } from "@/lib/chats";

const testNodeId = "99999999-9999-9999-9999-999999999999";
const scopedUserId = `${testNodeId}/aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa`;

const sampleChat = {
  id: `${testNodeId}/11111111-1111-1111-1111-111111111111`,
  name: "General",
  disappearAfterMinutes: 86400,
  createdAt: "2026-06-11T12:00:00.000Z",
  updatedAt: "2026-06-11T12:00:00.000Z",
};

const sampleWrap = {
  v: 1 as const,
  alg: "hybrid-kem-mlkem768-x25519-aes256gcm" as const,
  keyId: "key-1",
  kemCiphertext: "a",
  nonce: "b",
  ciphertext: "c",
};

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("formatChatUpdatedAt", () => {
  it("formats updated time for chat info", () => {
    const formatted = formatChatUpdatedAt("2026-06-11T15:30:00.000Z");
    expect(formatted).toContain("Jun");
    expect(formatted).toContain("11");
  });
});

describe("fetchChats", () => {
  it("requests chats for the current user", async () => {
    localStorage.setItem("messenger_id_token", "token");
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => [sampleChat],
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(
      fetchChats(`${testNodeId}/aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa`),
    ).resolves.toEqual([sampleChat]);

    expect(fetchMock).toHaveBeenCalledWith(
      `/api/v1/chat?user_id=${encodeURIComponent(`${testNodeId}/aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa`)}`,
      { headers: { Authorization: "Bearer token" } },
    );
  });
});

describe("createChat", () => {
  const userA = scopedUserId;
  const userB = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb";
  const userC = "cccccccc-cccc-cccc-cccc-cccccccccccc";
  const userD = "dddddddd-dddd-dddd-dddd-dddddddddddd";
  const scopedUserB = `${testNodeId}/${userB}`;
  const scopedUserC = `${testNodeId}/${userC}`;
  const scopedUserD = `${testNodeId}/${userD}`;

  function mockCreateChat(response: typeof sampleChat = sampleChat) {
    localStorage.setItem("messenger_id_token", "token");
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => response,
    });
    vi.stubGlobal("fetch", fetchMock);
    return fetchMock;
  }

  function expectCreateChatBody(fetchMock: ReturnType<typeof vi.fn>, usersUids: string[], name = "General") {
    expect(fetchMock).toHaveBeenCalledWith("/api/v1/chat", {
      method: "POST",
      headers: {
        Authorization: "Bearer token",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        name,
        users_uids: usersUids,
        disappear_after_minutes: 86400,
        e2ee: {
          key_id: "key-1",
          wraps: usersUids.map((userId) => ({
            user_id: userId,
            wrap: sampleWrap,
          })),
        },
      }),
    });
  }

  const baseInput = {
    keyId: "key-1",
    wraps: [{ userId: userA, wrap: sampleWrap }],
  };

  it("creates a solo chat with only the current user", async () => {
    const fetchMock = mockCreateChat();

    await expect(
      createChat({
        ...baseInput,
        name: "Notes",
        usersUids: [userA],
        wraps: [{ userId: userA, wrap: sampleWrap }],
      }),
    ).resolves.toEqual(sampleChat);

    expectCreateChatBody(fetchMock, [userA], "Notes");
  });

  it("creates a chat with the current user and one member", async () => {
    const fetchMock = mockCreateChat();

    await expect(
      createChat({
        ...baseInput,
        name: "General",
        usersUids: [userA, userB],
        wraps: [
          { userId: userA, wrap: sampleWrap },
          { userId: userB, wrap: sampleWrap },
        ],
      }),
    ).resolves.toEqual(sampleChat);

    expectCreateChatBody(fetchMock, [userA, scopedUserB]);
  });

  it("creates a chat with the current user and two members", async () => {
    const fetchMock = mockCreateChat();

    await expect(
      createChat({
        ...baseInput,
        name: "Project",
        usersUids: [userA, userB, userC],
        wraps: [
          { userId: userA, wrap: sampleWrap },
          { userId: userB, wrap: sampleWrap },
          { userId: userC, wrap: sampleWrap },
        ],
      }),
    ).resolves.toEqual(sampleChat);

    expectCreateChatBody(fetchMock, [userA, scopedUserB, scopedUserC], "Project");
  });

  it("creates a chat with the current user and three members", async () => {
    const fetchMock = mockCreateChat();

    await expect(
      createChat({
        ...baseInput,
        name: "Team",
        usersUids: [userA, userB, userC, userD],
        wraps: [
          { userId: userA, wrap: sampleWrap },
          { userId: userB, wrap: sampleWrap },
          { userId: userC, wrap: sampleWrap },
          { userId: userD, wrap: sampleWrap },
        ],
      }),
    ).resolves.toEqual(sampleChat);

    expectCreateChatBody(fetchMock, [userA, scopedUserB, scopedUserC, scopedUserD], "Team");
  });

  it("keeps already scoped member ids unchanged", async () => {
    const fetchMock = mockCreateChat();

    await expect(
      createChat({
        ...baseInput,
        name: "General",
        usersUids: [userA, scopedUserB, scopedUserC],
        wraps: [
          { userId: userA, wrap: sampleWrap },
          { userId: scopedUserB, wrap: sampleWrap },
          { userId: scopedUserC, wrap: sampleWrap },
        ],
      }),
    ).resolves.toEqual(sampleChat);

    expectCreateChatBody(fetchMock, [userA, scopedUserB, scopedUserC]);
  });

  it("scopes members using node id from any scoped user in the list", async () => {
    const fetchMock = mockCreateChat();

    await expect(
      createChat({
        ...baseInput,
        name: "General",
        usersUids: [userB, userA, userC],
        wraps: [
          { userId: userB, wrap: sampleWrap },
          { userId: userA, wrap: sampleWrap },
          { userId: userC, wrap: sampleWrap },
        ],
      }),
    ).resolves.toEqual(sampleChat);

    expectCreateChatBody(fetchMock, [scopedUserB, userA, scopedUserC]);
  });

  it("throws when the server rejects chat creation", async () => {
    localStorage.setItem("messenger_id_token", "token");
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: false,
      }),
    );

    await expect(
      createChat({
        ...baseInput,
        name: "General",
        usersUids: [userA, userB],
        wraps: [
          { userId: userA, wrap: sampleWrap },
          { userId: userB, wrap: sampleWrap },
        ],
      }),
    ).rejects.toThrow("failed to create chat");
  });
});

describe("getChatMembers", () => {
  it("requests the members of a chat", async () => {
    localStorage.setItem("messenger_id_token", "token");
    const members = [{ id: scopedUserId, isAdmin: true }];
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => members });
    vi.stubGlobal("fetch", fetchMock);

    await expect(getChatMembers(sampleChat.id)).resolves.toEqual(members);

    expect(fetchMock).toHaveBeenCalledWith(`/api/v1/chat/${sampleChat.id}/members`, {
      headers: { Authorization: "Bearer token" },
    });
  });

  it("throws when access is denied", async () => {
    localStorage.setItem("messenger_id_token", "token");
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 403 }));

    await expect(getChatMembers(sampleChat.id)).rejects.toThrow("chat access denied");
  });
});

describe("removeMember", () => {
  it("sends a DELETE for the member", async () => {
    localStorage.setItem("messenger_id_token", "token");
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 204 });
    vi.stubGlobal("fetch", fetchMock);

    await expect(removeMember(sampleChat.id, scopedUserId)).resolves.toBeUndefined();

    expect(fetchMock).toHaveBeenCalledWith(`/api/v1/chat/${sampleChat.id}/members/${scopedUserId}`, {
      method: "DELETE",
      headers: { Authorization: "Bearer token" },
    });
  });

  it("throws when the caller is not an admin", async () => {
    localStorage.setItem("messenger_id_token", "token");
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 403 }));

    await expect(removeMember(sampleChat.id, scopedUserId)).rejects.toThrow("chat admin required");
  });

  it("throws on other failures", async () => {
    localStorage.setItem("messenger_id_token", "token");
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 500 }));

    await expect(removeMember(sampleChat.id, scopedUserId)).rejects.toThrow("failed to remove chat member");
  });
});

describe("leaveChat", () => {
  it("sends a DELETE to the member route for the current user", async () => {
    localStorage.setItem("messenger_id_token", "token");
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 204 });
    vi.stubGlobal("fetch", fetchMock);

    await expect(leaveChat(sampleChat.id, scopedUserId)).resolves.toBeUndefined();

    expect(fetchMock).toHaveBeenCalledWith(`/api/v1/chat/${sampleChat.id}/members/${scopedUserId}`, {
      method: "DELETE",
      headers: { Authorization: "Bearer token" },
    });
  });

  it("passes the server message through on a 400", async () => {
    localStorage.setItem("messenger_id_token", "token");
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({ ok: false, status: 400, json: async () => ({ error: "you are the last admin" }) }),
    );

    await expect(leaveChat(sampleChat.id, scopedUserId)).rejects.toThrow("you are the last admin");
  });

  it("throws when access is denied", async () => {
    localStorage.setItem("messenger_id_token", "token");
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 403 }));

    await expect(leaveChat(sampleChat.id, scopedUserId)).rejects.toThrow("chat access denied");
  });

  it("throws on other failures", async () => {
    localStorage.setItem("messenger_id_token", "token");
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 500 }));

    await expect(leaveChat(sampleChat.id, scopedUserId)).rejects.toThrow("failed to leave chat");
  });
});

describe("addMembers", () => {
  it("posts the new users, key id and wraps in one request", async () => {
    localStorage.setItem("messenger_id_token", "token");
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 204 });
    vi.stubGlobal("fetch", fetchMock);

    await expect(
      addMembers(sampleChat.id, [scopedUserId], "key-2", [{ userId: scopedUserId, wrap: sampleWrap }]),
    ).resolves.toBeUndefined();

    expect(fetchMock).toHaveBeenCalledWith(`/api/v1/chat/${sampleChat.id}/members`, {
      method: "POST",
      headers: { Authorization: "Bearer token", "Content-Type": "application/json" },
      body: JSON.stringify({
        user_ids: [scopedUserId],
        key_id: "key-2",
        wraps: [{ user_id: scopedUserId, wrap: sampleWrap }],
      }),
    });
  });

  it("throws when the caller is not an admin", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 403 }));
    await expect(addMembers(sampleChat.id, [scopedUserId], "k", [])).rejects.toThrow("chat admin required");
  });

  it("includes the server-provided names when a user is already a member", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: false,
        status: 409,
        json: async () => ({ error: `${scopedUserId} is already a member` }),
      }),
    );
    await expect(addMembers(sampleChat.id, [scopedUserId], "k", [])).rejects.toThrow(
      `already a member: ${scopedUserId} is already a member`,
    );
  });

  it("still reports a conflict without a readable body", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: false,
        status: 409,
        json: async () => {
          throw new Error("no body");
        },
      }),
    );
    await expect(addMembers(sampleChat.id, [scopedUserId], "k", [])).rejects.toThrow("already a member");
  });

  it("throws on other failures", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 500 }));
    await expect(addMembers(sampleChat.id, [scopedUserId], "k", [])).rejects.toThrow(
      "failed to add chat members",
    );
  });
});

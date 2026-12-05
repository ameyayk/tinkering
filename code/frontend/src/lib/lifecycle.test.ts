import { describe, expect, it } from "vitest";
import { STATUSES, TRANSITIONS, actionLabel } from "./lifecycle";

describe("TRANSITIONS", () => {
  it("matches the lifecycle in api.json", () => {
    expect(TRANSITIONS).toEqual({
      CREATED: ["IN_PROGRESS", "BLOCKED", "DONE"],
      IN_PROGRESS: ["BLOCKED", "DONE"],
      BLOCKED: ["IN_PROGRESS", "DONE"],
      DONE: ["IN_PROGRESS"],
    });
  });

  it("never leads back to CREATED or to the same status", () => {
    for (const from of STATUSES) {
      expect(TRANSITIONS[from]).not.toContain("CREATED");
      expect(TRANSITIONS[from]).not.toContain(from);
    }
  });
});

describe("actionLabel", () => {
  it("names moves back to IN_PROGRESS by where they come from", () => {
    expect(actionLabel("CREATED", "IN_PROGRESS")).toBe("Start");
    expect(actionLabel("BLOCKED", "IN_PROGRESS")).toBe("Unblock");
    expect(actionLabel("DONE", "IN_PROGRESS")).toBe("Reopen");
  });
});

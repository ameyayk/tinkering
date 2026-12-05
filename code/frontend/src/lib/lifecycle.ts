import type { TodoStatus } from "../api/types";

export const STATUSES: TodoStatus[] = ["CREATED", "IN_PROGRESS", "BLOCKED", "DONE"];

export const STATUS_LABEL: Record<TodoStatus, string> = {
  CREATED: "Created",
  IN_PROGRESS: "In progress",
  BLOCKED: "Blocked",
  DONE: "Done",
};

/** The allowed status changes, as in api.json. The server enforces them;
 *  the UI only offers these. */
export const TRANSITIONS: Record<TodoStatus, TodoStatus[]> = {
  CREATED: ["IN_PROGRESS", "BLOCKED", "DONE"],
  IN_PROGRESS: ["BLOCKED", "DONE"],
  BLOCKED: ["IN_PROGRESS", "DONE"],
  DONE: ["IN_PROGRESS"],
};

/** The button label for moving from one status to another. */
export function actionLabel(from: TodoStatus, to: TodoStatus): string {
  switch (to) {
    case "IN_PROGRESS":
      return from === "DONE" ? "Reopen" : from === "BLOCKED" ? "Unblock" : "Start";
    case "BLOCKED":
      return "Mark blocked";
    case "DONE":
      return "Mark done";
    default:
      return STATUS_LABEL[to];
  }
}

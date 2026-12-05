import type { TodoStatus } from "../api/types";
import { STATUS_LABEL } from "../lib/lifecycle";

export function StatusBadge({ status }: { status: TodoStatus }) {
  return <span className={`badge badge-${status.toLowerCase()}`}>{STATUS_LABEL[status]}</span>;
}

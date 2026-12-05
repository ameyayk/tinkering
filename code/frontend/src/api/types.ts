// Types generated from API-Specs/api.json (npm run gen:api), with short names.
import type { components } from "./schema";

type Schemas = components["schemas"];

export type Role = Schemas["Role"];
export type User = Schemas["User"];
export type UserSummary = Schemas["UserSummary"];
export type UserPage = Schemas["UserPage"];
export type AuthToken = Schemas["AuthToken"];

export type TodoStatus = Schemas["TodoStatus"];
export type Todo = Schemas["Todo"];
export type TodoPage = Schemas["TodoPage"];
export type CreateTodoRequest = Schemas["CreateTodoRequest"];
export type UpdateTodoRequest = Schemas["UpdateTodoRequest"];

export type AgingReport = Schemas["AgingReport"];
export type AgingBucket = Schemas["AgingBucket"];

export type TokenRevocation = Schemas["TokenRevocation"];
export type TokenRevocationPage = Schemas["TokenRevocationPage"];
export type UserRevocation = Schemas["UserRevocation"];
export type UserRevocationPage = Schemas["UserRevocationPage"];

export type ErrorBody = Schemas["Error"];

export type TodoSort = "-createdAt" | "createdAt" | "dueBy" | "-dueBy" | "updatedAt" | "-updatedAt";

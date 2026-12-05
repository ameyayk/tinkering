import { Link, Route, Routes } from "react-router";
import { ReportsPage } from "./admin/ReportsPage";
import { SessionsPage } from "./admin/SessionsPage";
import { LoginPage } from "./auth/LoginPage";
import { OAuthCallback } from "./auth/OAuthCallback";
import { Layout, RequireAdmin, RequireAuth } from "./components/Layout";
import { TodoDetailPage } from "./todos/TodoDetailPage";
import { TodosPage } from "./todos/TodosPage";

export function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/auth/callback" element={<OAuthCallback />} />
      <Route
        element={
          <RequireAuth>
            <Layout />
          </RequireAuth>
        }
      >
        <Route index element={<TodosPage />} />
        <Route path="todos/:todoId" element={<TodoDetailPage />} />
        <Route path="admin" element={<RequireAdmin />}>
          <Route path="reports" element={<ReportsPage />} />
          <Route path="sessions" element={<SessionsPage />} />
        </Route>
        <Route
          path="*"
          element={
            <main className="page">
              <h1>Page not found</h1>
              <Link to="/">Back to todos</Link>
            </main>
          }
        />
      </Route>
    </Routes>
  );
}

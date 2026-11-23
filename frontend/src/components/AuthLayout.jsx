import { Outlet } from "react-router";

export function AuthLayout() {
  return (
    <div className="auth">
      <section className="auth-form round">
        <Outlet />
      </section>
    </div>
  );
}

import { NavLink, Outlet } from "react-router";

import { useSession } from "../session.jsx";
import { Avatar, Brand } from "./ui.jsx";

const navClass = ({ isActive }) => (isActive ? "cut active" : undefined);

export function Shell() {
  const { user, signOut } = useSession();

  return (
    <div className="shell">
      <aside className="sidebar">
        <Brand />
        <nav className="nav">
          <NavLink to="/" end className={navClass}>
            Wallets
          </NavLink>
          {user.is_admin && (
            <>
              <NavLink to="/rules" className={navClass}>
                Fraud rules
              </NavLink>
              <NavLink to="/holds" className={navClass}>
                Held transfers
              </NavLink>
              <NavLink to="/decisions" className={navClass}>
                Decisions
              </NavLink>
              <NavLink to="/health" className={navClass}>
                Health
              </NavLink>
            </>
          )}
          <NavLink to="/profile" className={navClass}>
            Profile
          </NavLink>
        </nav>
        <div className="foot">
          <div className="who">
            <Avatar name={user.name} />
            <div>
              <strong>{user.name}</strong>
              <small>@{user.tag}</small>
            </div>
          </div>
          <button className="btn" onClick={signOut}>
            Sign out
          </button>
        </div>
      </aside>
      <main className="content">
        <Outlet />
      </main>
    </div>
  );
}

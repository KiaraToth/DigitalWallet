import { Avatar, Panel } from "../../components/ui.jsx";
import { formatDate } from "../../format.js";

export function SummaryPanel({ user }) {
  return (
    <Panel tone="kelp">
      <div className="summary">
        <Avatar name={user.name} large />
        <strong className="title">{user.name}</strong>
        <span className="tag">@{user.tag}</span>
        <span className="small">{user.email}</span>
      </div>
      <div className="cells">
        <div>
          <span className="label">Role</span>
          <span>{user.is_admin ? "Admin" : "User"}</span>
        </div>
        <div>
          <span className="label">Member since</span>
          <span>{formatDate(user.created_at, user.time_zone)}</span>
        </div>
      </div>
    </Panel>
  );
}

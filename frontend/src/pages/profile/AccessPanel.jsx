import { Panel } from "../../components/ui.jsx";

export function AccessPanel({ user }) {
  const permissions = ["Wallets and transfers"];
  if (user.is_admin) permissions.push("Fraud rules", "Held transfer review");

  return (
    <Panel title="Access">
      <div className="panel-body badges">
        {permissions.map((name) => (
          <span key={name} className="pill ok">
            {name}
          </span>
        ))}
      </div>
    </Panel>
  );
}

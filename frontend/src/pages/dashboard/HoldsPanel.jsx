import { Link } from "react-router";

import { api } from "../../api.js";
import { Panel } from "../../components/ui.jsx";
import { useData } from "../../hooks.js";

const loadHolds = async () => (await api("GET", "/holds")).holds;

export function HoldsPanel() {
  const { data: holds } = useData(loadHolds);
  if (!holds) return null;

  return (
    <Panel title="Held transfers" tone="kelp">
      <div className="panel-body stack-small">
        <span className="value">{holds.length === 0 ? "Nothing to review" : `${holds.length} waiting for review`}</span>
        <Link to="/holds" className="btn">
          Open the review queue
        </Link>
      </div>
    </Panel>
  );
}

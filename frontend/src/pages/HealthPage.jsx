import { useEffect, useState } from "react";

import { api } from "../api.js";
import { PageHeader, Panel } from "../components/ui.jsx";
import { formatDateTime, grafanaDashboardUrl, grafanaPanels, grafanaPanelUrl, overallLine } from "../format.js";
import { useData } from "../hooks.js";
import { useSession } from "../session.jsx";

const refreshEvery = 10_000;

const loadHealth = () => api("GET", "/admin/health");

// Grafana is there only when the program was given GRAFANA_URL (Docker Compose does).
async function grafanaIsThere() {
  try {
    const response = await fetch("/grafana/api/health");
    const body = await response.json();
    return response.ok && body.database === "ok";
  } catch {
    return false;
  }
}

function StatusCard({ part }) {
  return (
    <div className={`health-card ${part.status}`}>
      <div className="between">
        <h3>{part.name}</h3>
        <span className={`pill ${part.status}`}>{part.status}</span>
      </div>
      <p>{part.detail}</p>
    </div>
  );
}

export function HealthPage() {
  const { user } = useSession();
  const { data: report, error, reload } = useData(loadHealth);
  const [grafana, setGrafana] = useState(null);

  useEffect(() => {
    const timer = setInterval(reload, refreshEvery);
    return () => clearInterval(timer);
  }, [reload]);

  useEffect(() => {
    grafanaIsThere().then(setGrafana);
  }, []);

  return (
    <>
      <PageHeader title="Health">
        {error ? (
          <span className="msg bad">{error}</span>
        ) : (
          report && <span className={`pill ${report.status}`}>{overallLine(report)}</span>
        )}
      </PageHeader>

      <Panel title="Parts">
        <div className="health-cards">
          {report?.components.map((part) => <StatusCard key={part.name} part={part} />)}
        </div>
        {report && (
          <div className="panel-body">
            <p className="sub">
              Checked {formatDateTime(report.checked_at, user.time_zone)}. Refreshes every 10 seconds. “off” means the part is not set up and
              something else is used.
            </p>
          </div>
        )}
      </Panel>

      {grafana && (
        <Panel
          title="Metrics"
          actions={
            <a className="btn small" href={grafanaDashboardUrl} target="_blank" rel="noreferrer">
              Open in Grafana
            </a>
          }
        >
          <div className="grafana-panels">
            {grafanaPanels.map((panel) => (
              <iframe key={panel.id} title={panel.title} src={grafanaPanelUrl(panel.id)} loading="lazy" />
            ))}
          </div>
        </Panel>
      )}
      {grafana === false && (
        <Panel title="Metrics">
          <div className="panel-body">
            <p className="sub">Grafana is not set up here, so there are no graphs. Run the program with Docker Compose to see them.</p>
          </div>
        </Panel>
      )}
    </>
  );
}

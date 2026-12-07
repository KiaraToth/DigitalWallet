import { useCallback } from "react";

import { api } from "../../api.js";
import { Panel } from "../../components/ui.jsx";
import { describeCondition, formatDateTime } from "../../format.js";
import { useData } from "../../hooks.js";
import { useSession } from "../../session.jsx";

export function RuleHistory({ ruleID }) {
  const { user } = useSession();
  const load = useCallback(async () => (await api("GET", `/rules/${ruleID}/history`)).versions, [ruleID]);
  const { data: versions } = useData(load);

  return (
    <Panel title="Version history">
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Version</th>
              <th>Rule</th>
              <th>Changed by</th>
              <th>When</th>
            </tr>
          </thead>
          <tbody>
            {versions?.map((version) => (
              <tr key={version.version}>
                <td>{version.version}</td>
                <td>
                  {version.enabled ? `${version.action}, priority ${version.priority}` : "disabled"}
                  <span className="sub">{version.when.all.map(describeCondition).join(" and ")}</span>
                </td>
                <td>{version.changed_by ? `@${version.changed_by}` : "default rules"}</td>
                <td>{formatDateTime(version.changed_at, user.time_zone)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

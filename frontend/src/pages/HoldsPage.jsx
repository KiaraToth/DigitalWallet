import { api } from "../api.js";
import { Feedback, PageHeader, Panel } from "../components/ui.jsx";
import { formatDateTime } from "../format.js";
import { useAction, useData } from "../hooks.js";
import { useSession } from "../session.jsx";

const loadHolds = async () => (await api("GET", "/holds?limit=200")).holds;

export function HoldsPage() {
  const { user } = useSession();
  const { data: holds, error, reload } = useData(loadHolds);
  const [state, run] = useAction();

  function resolve(hold, decision) {
    run(async () => {
      await api("POST", `/holds/${hold.id}/${decision}`);
      await reload();
      return `${decision === "approve" ? "Approved" : "Declined"}: ${hold.amount} ${hold.currency} from @${hold.from_tag}.`;
    });
  }

  return (
    <>
      <PageHeader title="Held transfers" />
      <Panel title="Review queue">
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Sent</th>
                <th>Route</th>
                <th className="num">Amount</th>
                <th>Expires</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {holds?.length === 0 && (
                <tr>
                  <td colSpan={5} className="empty">
                    Nothing to review.
                  </td>
                </tr>
              )}
              {holds?.map((hold) => (
                <tr key={hold.id}>
                  <td>{formatDateTime(hold.created_at, user.time_zone)}</td>
                  <td>
                    @{hold.from_tag} → @{hold.to_tag}
                  </td>
                  <td className="num">
                    {hold.amount} {hold.currency}
                    {hold.currency !== hold.to_currency && (
                      <span className="sub">
                        as {hold.to_amount} {hold.to_currency}
                      </span>
                    )}
                  </td>
                  <td>{formatDateTime(hold.expires_at, user.time_zone)}</td>
                  <td className="actions-cell">
                    <button className="btn small" disabled={state.busy} onClick={() => resolve(hold, "approve")}>
                      Approve
                    </button>
                    <button className="btn small" disabled={state.busy} onClick={() => resolve(hold, "decline")}>
                      Decline
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="panel-body">
          <Feedback state={error ? { error } : state} />
        </div>
      </Panel>
    </>
  );
}

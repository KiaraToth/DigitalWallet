import { Link } from "react-router";

import { Panel } from "../../components/ui.jsx";
import { describeMovement, formatDateTime, words } from "../../format.js";

const resultTone = { posted: "ok", held: "", declined: "bad" };

// Admins can open the decision; everyone sees its number.
function Decision({ transfer, isAdmin }) {
  if (!transfer.decision_id) return "—";
  if (!isAdmin) return `#${transfer.decision_id}`;
  return <Link to={`/decisions?transfer=${transfer.id}`}>#{transfer.decision_id}</Link>;
}

export function TransferStream({ transfers, myTag, timeZone, isAdmin }) {
  return (
    <Panel title="Transfers">
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Time</th>
              <th>Route</th>
              <th className="num">Amount</th>
              <th>Result</th>
              <th>Decision</th>
            </tr>
          </thead>
          <tbody>
            {transfers.length === 0 && (
              <tr>
                <td colSpan={5} className="empty">
                  No transfers yet.
                </td>
              </tr>
            )}
            {transfers.map((transfer) => {
              const { route, amount } = describeMovement(transfer, myTag);
              return (
                <tr key={transfer.id}>
                  <td>{formatDateTime(transfer.created_at, timeZone)}</td>
                  <td>{route}</td>
                  <td className="num">{amount}</td>
                  <td>
                    <span className={`pill ${resultTone[transfer.status]}`}>{transfer.status}</span>
                    {transfer.reason && <span className="sub">{words(transfer.reason)}</span>}
                  </td>
                  <td>
                    <Decision transfer={transfer} isAdmin={isAdmin} />
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

import { Panel } from "../../components/ui.jsx";
import { describeMovement, formatDateTime, words } from "../../format.js";

const resultTone = { posted: "ok", held: "", declined: "bad" };

export function TransferStream({ transfers, myTag, timeZone }) {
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
            </tr>
          </thead>
          <tbody>
            {transfers.length === 0 && (
              <tr>
                <td colSpan={4} className="empty">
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
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

import { useRef, useState } from "react";

import { api, ApiError } from "../../api.js";
import { Feedback, Field, Panel } from "../../components/ui.jsx";
import { describeResult } from "../../format.js";
import { useAction } from "../../hooks.js";

const actions = { send: "Send", topUp: "Top up", withdraw: "Withdraw" };

export function MoveMoneyPanel({ wallets, wallet, onSelect, onMoved }) {
  const [action, setAction] = useState("send");
  const [to, setTo] = useState("");
  const [amount, setAmount] = useState("");
  const [state, run] = useAction();
  const key = useRef(crypto.randomUUID());

  if (!wallet) {
    return (
      <Panel title="Move money" tone="kelp">
        <p className="panel-body">Open a wallet first.</p>
      </Panel>
    );
  }

  function change(setter) {
    return (event) => {
      key.current = crypto.randomUUID();
      setter(event.target.value);
    };
  }

  function request() {
    const options = { idempotencyKey: key.current };
    if (action === "topUp") return api("POST", `/wallets/${wallet.id}/top-ups`, { amount }, options);
    if (action === "withdraw") return api("POST", `/wallets/${wallet.id}/withdrawals`, { amount }, options);
    return api("POST", "/transfers", { from_wallet: wallet.id, to_user: to, amount }, options);
  }

  function submit(event) {
    event.preventDefault();
    run(async () => {
      try {
        const transfer = await request();
        key.current = crypto.randomUUID();
        await onMoved();
        const result = describeResult(transfer);
        if (result.tone === "error") throw new Error(result.text);
        setAmount("");
        return result.text;
      } catch (error) {
        if (error instanceof ApiError) key.current = crypto.randomUUID();
        throw error;
      }
    });
  }

  return (
    <Panel title="Move money" tone="kelp">
      <form className="panel-body stack" onSubmit={submit}>
        <Field label="From wallet">
          <select value={wallet.id} onChange={(event) => onSelect(event.target.value)}>
            {wallets.map((option) => (
              <option key={option.id} value={option.id}>
                {option.currency}, {option.balance}
              </option>
            ))}
          </select>
        </Field>
        <div className="segments">
          {Object.entries(actions).map(([name, label]) => (
            <button
              key={name}
              type="button"
              className={name === action ? "on" : undefined}
              onClick={() => {
                setAction(name);
                setTo("");
                key.current = crypto.randomUUID();
              }}
            >
              {label}
            </button>
          ))}
        </div>
        {action === "send" && (
          <Field label="To usertag">
            <input required autoComplete="off" value={to} onChange={change(setTo)} />
          </Field>
        )}
        <Field label={`Amount (${wallet.currency})`}>
          <input required inputMode="decimal" autoComplete="off" value={amount} onChange={change(setAmount)} />
        </Field>
        <Feedback state={state} />
        <button className="btn primary cut block" disabled={state.busy}>
          {actions[action]}
        </button>
      </form>
    </Panel>
  );
}

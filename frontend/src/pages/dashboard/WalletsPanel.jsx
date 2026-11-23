import { useState } from "react";

import { api } from "../../api.js";
import { Feedback, Panel } from "../../components/ui.jsx";
import { useAction, useData } from "../../hooks.js";

const loadCurrencies = async () => (await api("GET", "/currencies")).currencies;

export function WalletsPanel({ wallets, selected, onSelect, onChange }) {
  const { data: currencies } = useData(loadCurrencies);
  const [currency, setCurrency] = useState("EUR");
  const [confirming, setConfirming] = useState(null);
  const [state, run] = useAction();

  function open(event) {
    event.preventDefault();
    run(async () => {
      const wallet = await api("POST", "/wallets", { currency });
      onSelect(wallet.id);
      await onChange();
    });
  }

  function remove(id) {
    if (confirming !== id) return setConfirming(id);
    setConfirming(null);
    run(async () => {
      await api("DELETE", `/wallets/${id}`);
      await onChange();
    });
  }

  return (
    <Panel title="Your wallets">
      <ul className="wallets">
        {wallets.length === 0 && <li className="panel-body">No wallets yet. Open one below.</li>}
        {wallets.map((wallet) => (
          <li key={wallet.id} className={wallet.id === selected ? "on" : undefined}>
            <button className="wallet" onClick={() => onSelect(wallet.id)}>
              <span className="pill">{wallet.currency}</span>
              <span className="value">
                {wallet.balance} {wallet.currency}
              </span>
              {Number(wallet.held) > 0 && <span className="sub">{wallet.held} held</span>}
            </button>
            <button className="btn small" onClick={() => remove(wallet.id)}>
              {confirming === wallet.id ? "Confirm" : "Remove"}
            </button>
          </li>
        ))}
      </ul>
      <form className="panel-body row" onSubmit={open}>
        <select aria-label="Currency of the new wallet" value={currency} onChange={(event) => setCurrency(event.target.value)}>
          {(currencies ?? []).map((option) => (
            <option key={option.code}>{option.code}</option>
          ))}
        </select>
        <button className="btn" disabled={state.busy}>
          Open wallet
        </button>
        <Feedback state={state} />
      </form>
    </Panel>
  );
}

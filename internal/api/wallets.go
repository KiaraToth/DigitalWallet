package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"digitalwallet/internal/ledger"
	"digitalwallet/internal/money"
)

type walletView struct {
	ID        string    `json:"id"`
	Currency  string    `json:"currency"`
	Balance   string    `json:"balance"`
	Held      string    `json:"held"`
	CreatedAt time.Time `json:"created_at"`
}

type transferView struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"`
	Reason     *string    `json:"reason,omitempty"`
	FromWallet string     `json:"from_wallet"`
	ToWallet   *string    `json:"to_wallet,omitempty"`
	FromTag    *string    `json:"from_tag,omitempty"`
	ToTag      *string    `json:"to_tag,omitempty"`
	Amount     string     `json:"amount"`
	Currency   string     `json:"currency"`
	ToAmount   string     `json:"to_amount"`
	ToCurrency string     `json:"to_currency"`
	Rate       string     `json:"rate"`
	CreatedAt  time.Time  `json:"created_at"`
	PostedAt   *time.Time `json:"posted_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	DecisionID *int64     `json:"decision_id,omitempty"`
}

type currencies struct {
	byCode map[string]money.Currency
	base   money.Currency
	all    []money.Currency
}

func (s *Server) loadCurrencies(ctx context.Context) (currencies, error) {
	all, base, err := s.ledger.Currencies(ctx)
	byCode := make(map[string]money.Currency, len(all))
	for _, currency := range all {
		byCode[currency.Code] = currency
	}
	return currencies{byCode: byCode, base: base, all: all}, err
}

func (c currencies) format(units int64, code string) string {
	return money.Format(units, c.byCode[code])
}

func (c currencies) wallet(wallet ledger.Wallet) walletView {
	return walletView{ID: wallet.ID, Currency: wallet.Currency, Balance: c.format(wallet.Balance, wallet.Currency),
		Held: c.format(wallet.Held, wallet.Currency), CreatedAt: wallet.CreatedAt.UTC()}
}

func (c currencies) transfer(item ledger.HistoryItem) transferView {
	t := item.Transfer
	view := transferView{ID: t.ID, Kind: t.Kind, Status: t.Status, Reason: t.Reason,
		FromWallet: t.FromAccount, ToWallet: t.ToAccount, FromTag: item.FromTag, ToTag: item.ToTag,
		Amount: c.format(t.Amount, t.Currency), Currency: t.Currency,
		ToAmount: c.format(t.ToAmount, t.ToCurrency), ToCurrency: t.ToCurrency,
		Rate: plainNumber(t.Rate), CreatedAt: t.CreatedAt.UTC(), DecisionID: t.DecisionID}
	if t.PostedAt != nil {
		posted := t.PostedAt.UTC()
		view.PostedAt = &posted
	}
	return view
}

func plainNumber(decimal string) string {
	if !strings.Contains(decimal, ".") {
		return decimal
	}
	return strings.TrimSuffix(strings.TrimRight(decimal, "0"), ".")
}

func (c currencies) transfers(items []ledger.HistoryItem) []transferView {
	views := make([]transferView, len(items))
	for i, item := range items {
		views[i] = c.transfer(item)
	}
	return views
}

func (s *Server) currencies(w http.ResponseWriter, r *http.Request) error {
	loaded, err := s.loadCurrencies(r.Context())
	if err != nil {
		return err
	}
	views := make([]map[string]any, len(loaded.all))
	for i, currency := range loaded.all {
		views[i] = map[string]any{"code": currency.Code, "decimals": currency.Decimals, "rate": plainNumber(currency.Rate.FloatString(8))}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"base": loaded.base.Code, "currencies": views})
}

func (s *Server) wallets(w http.ResponseWriter, r *http.Request, me signedIn) error {
	loaded, err := s.loadCurrencies(r.Context())
	if err != nil {
		return err
	}
	wallets, err := s.ledger.Wallets(r.Context(), me.user.ID)
	if err != nil {
		return err
	}

	var available, held int64
	views := make([]walletView, len(wallets))
	for i, wallet := range wallets {
		views[i] = loaded.wallet(wallet)
		available += loaded.inBase(wallet.Balance, wallet.Currency)
		held += loaded.inBase(wallet.Held, wallet.Currency)
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"base_currency": loaded.base.Code,
		"total":         money.Format(available+held, loaded.base),
		"available":     money.Format(available, loaded.base),
		"held":          money.Format(held, loaded.base),
		"wallets":       views,
	})
}

func (c currencies) inBase(units int64, code string) int64 {
	converted, err := money.Convert(units, c.byCode[code], c.base)
	if err != nil {
		return 0
	}
	return converted
}

func (s *Server) openWallet(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var body struct {
		Currency string `json:"currency"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	wallet, err := s.ledger.OpenWallet(r.Context(), me.user.ID, body.Currency)
	if err != nil {
		return err
	}
	loaded, err := s.loadCurrencies(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, loaded.wallet(wallet))
}

func (s *Server) closeWallet(w http.ResponseWriter, r *http.Request, me signedIn) error {
	if err := s.ledger.CloseWallet(r.Context(), me.user.ID, r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) walletHistory(w http.ResponseWriter, r *http.Request, me signedIn) error {
	return s.writeHistory(w, r, me, r.PathValue("id"))
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, me signedIn) error {
	return s.writeHistory(w, r, me, "")
}

func (s *Server) writeHistory(w http.ResponseWriter, r *http.Request, me signedIn, walletID string) error {
	count, err := limit(r)
	if err != nil {
		return err
	}
	items, err := s.ledger.History(r.Context(), me.user.ID, walletID, count)
	if err != nil {
		return err
	}
	loaded, err := s.loadCurrencies(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"transfers": loaded.transfers(items)})
}

func (s *Server) topUp(w http.ResponseWriter, r *http.Request, me signedIn) error {
	return s.moveCash(w, r, me, s.ledger.TopUp)
}

func (s *Server) withdraw(w http.ResponseWriter, r *http.Request, me signedIn) error {
	return s.moveCash(w, r, me, s.ledger.Withdraw)
}

type cashMove func(ctx context.Context, userID, key, walletID, amount string) (ledger.Transfer, error)

func (s *Server) moveCash(w http.ResponseWriter, r *http.Request, me signedIn, move cashMove) error {
	var body struct {
		Amount string `json:"amount"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	transfer, err := move(r.Context(), me.user.ID, r.Header.Get("Idempotency-Key"), r.PathValue("id"), body.Amount)
	if err != nil {
		return err
	}
	return s.writeTransfer(w, r, transfer)
}

func (s *Server) send(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var body struct {
		FromWallet string `json:"from_wallet"`
		ToUser     string `json:"to_user"`
		ToWallet   string `json:"to_wallet"`
		Amount     string `json:"amount"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	transfer, err := s.ledger.Send(r.Context(), me.user.ID, r.Header.Get("Idempotency-Key"), ledger.SendRequest{
		FromWallet: body.FromWallet, ToUser: body.ToUser, ToWallet: body.ToWallet, Amount: body.Amount,
	})
	if err != nil {
		return err
	}
	return s.writeTransfer(w, r, transfer)
}

func (s *Server) writeTransfer(w http.ResponseWriter, r *http.Request, transfer ledger.Transfer) error {
	loaded, err := s.loadCurrencies(r.Context())
	if err != nil {
		return err
	}
	status := map[string]int{ledger.Posted: http.StatusCreated, ledger.Held: http.StatusAccepted, ledger.Declined: http.StatusOK}
	return writeJSON(w, status[transfer.Status], loaded.transfer(ledger.HistoryItem{Transfer: transfer}))
}

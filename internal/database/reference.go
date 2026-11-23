package database

var referenceData = []string{
	`INSERT INTO currencies (code, decimals, rate, is_base) VALUES
		('EUR', 2, 1, true),
		('USD', 2, 1.08, false),
		('HUF', 0, 395, false)
	ON CONFLICT (code) DO NOTHING`,

	`INSERT INTO accounts (kind, currency)
	SELECT kind, code FROM currencies CROSS JOIN (VALUES ('holds'), ('fx')) AS kinds (kind)
	ON CONFLICT DO NOTHING`,

	`INSERT INTO accounts (kind, currency)
	SELECT 'system', code FROM currencies CROSS JOIN generate_series(1, 4) AS system_account_number
	WHERE NOT EXISTS (
		SELECT 1 FROM accounts WHERE accounts.kind = 'system' AND accounts.currency = currencies.code
	)`,

	`INSERT INTO rules (rule_id, enabled, definition)
	SELECT rule_id, true, definition::jsonb FROM (VALUES
		('amount-limit', '{"rule_id": "amount-limit", "priority": 10, "action": "decline",
			"when": {"all": [{"metric": "amount", "op": ">", "value": 10000}]}}'),
		('velocity-1m', '{"rule_id": "velocity-1m", "priority": 20, "action": "decline",
			"when": {"all": [{"metric": "transfer_count", "window_seconds": 60, "op": ">=", "value": 5}]}}')
	) AS defaults (rule_id, definition)
	WHERE NOT EXISTS (SELECT 1 FROM rules)`,
}

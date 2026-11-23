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
}

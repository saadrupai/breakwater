package payment

import "errors"

// Charge takes money from a card. Amounts are in cents.
func Charge(amount int64, card string) (string, error) {
	if amount <= 0 {
		return "", errors.New("amount must be positive")
	}
	if card == "" {
		return "", errors.New("card required")
	}
	return "ch_1", nil
}

// Refund returns money.
func Refund(chargeID string, amount int64) error {
	if amount <= 0 {
		return errors.New("amount must be positive")
	}
	return nil
}

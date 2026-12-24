package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestM18LedgerRehearsal(t *testing.T) {
	var output bytes.Buffer
	if err := runLedgerRehearsal(t.Context(), []string{"-users", "5"}, &output); err != nil {
		t.Fatal(err)
	}
	var report rehearsalReport
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Cutover.Generation != 2 || report.Cutover.VerifiedAt == 0 || report.Pending != 1 || report.Processed != 1 || report.Receipts != 10 || report.NewBalance != 29986667 || report.RecoveryBalance != 143904000 {
		t.Fatal(report)
	}
	if err := runLedgerRehearsal(t.Context(), []string{"-db-dsn", "external"}, &output); err == nil {
		t.Fatal("external ledger accepted")
	}
}

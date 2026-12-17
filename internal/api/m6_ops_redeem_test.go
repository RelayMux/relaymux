package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM6RedeemCodesAdminListJoinAndPurgeInvalid(t *testing.T) {
	ctx := t.Context()
	srv, st := openM6APITestServer(t)
	admin, adminTok, adminCSRF := m6APIUser(t, srv, "m6-redeem-admin@example.test", domain.RoleAdmin)
	customer, customerTok, customerCSRF := m6APIUser(t, srv, "m6-redeem-user@example.test", domain.RoleUser)

	createBatch := func(body map[string]any) domain.RedeemBatchCreated {
		t.Helper()
		rec := m6APICall(t, srv, http.MethodPost, "/api/v1/admin/redeem-batches", m6APIJSON(t, body), adminTok, adminCSRF, http.StatusCreated)
		var created domain.RedeemBatchCreated
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatalf("decode created batch: %v body=%s", err, rec.Body.String())
		}
		return created
	}
	now := time.Now().UTC()
	expiredBatch := createBatch(map[string]any{
		"kind": "wallet", "amount_micro": 2_500_000, "code_count": 2,
		"code_expires_at": now.Add(-24 * time.Hour).Format(time.RFC3339),
	})
	activeBatch := createBatch(map[string]any{
		"kind": "wallet", "amount_micro": 3_500_000, "code_count": 2,
		"code_expires_at": now.Add(24 * time.Hour).Format(time.RFC3339),
	})
	neverBatch := createBatch(map[string]any{
		"kind": "wallet", "amount_micro": 4_500_000, "code_count": 1,
	})
	revokedBatch := createBatch(map[string]any{
		"kind": "wallet", "amount_micro": 5_500_000, "code_count": 1,
		"code_expires_at": now.Add(48 * time.Hour).Format(time.RFC3339),
	})
	m6APICall(t, srv, http.MethodPost, "/api/v1/portal/redeem",
		m6APIJSON(t, map[string]any{"code": activeBatch.Codes[0]}), customerTok, customerCSRF, http.StatusOK)
	m6APICall(t, srv, http.MethodPost, "/api/v1/admin/redeem-batches/"+revokedBatch.Batch.ID+"/revoke",
		"", adminTok, adminCSRF, http.StatusOK)

	// Paged listing with joined batch metadata and redeemer email.
	allRec := m6APICall(t, srv, http.MethodGet, "/api/v1/admin/redeem-codes", "", adminTok, "", http.StatusOK)
	var envelope map[string]any
	if err := json.Unmarshal(allRec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode redeem page envelope: %v", err)
	}
	if len(envelope) != 2 || envelope["items"] == nil || envelope["total"] != float64(6) {
		t.Fatalf("redeem page envelope = %s, want {items,total}", allRec.Body.String())
	}
	rawAll := allRec.Body.String()
	if strings.Contains(rawAll, "code_hash") {
		t.Fatalf("redeem rows leaked code_hash: %s", rawAll)
	}
	for _, created := range []domain.RedeemBatchCreated{expiredBatch, activeBatch, neverBatch, revokedBatch} {
		for _, code := range created.Codes {
			if strings.Contains(rawAll, code) {
				t.Fatalf("redeem rows leaked plaintext code %q", code)
			}
		}
	}
	var page domain.RedeemCodePage
	if err := json.Unmarshal(allRec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode redeem page: %v", err)
	}
	if page.Total != 6 || len(page.Items) != 6 {
		t.Fatalf("redeem page total=%d len=%d, want 6/6", page.Total, len(page.Items))
	}
	byBatch := map[string][]domain.RedeemCodeRow{}
	for _, row := range page.Items {
		byBatch[row.BatchID] = append(byBatch[row.BatchID], row)
	}
	if len(byBatch[expiredBatch.Batch.ID]) != 2 || len(byBatch[activeBatch.Batch.ID]) != 2 ||
		len(byBatch[neverBatch.Batch.ID]) != 1 || len(byBatch[revokedBatch.Batch.ID]) != 1 {
		t.Fatalf("per-batch row counts mismatch: %+v", byBatch)
	}
	for _, row := range byBatch[expiredBatch.Batch.ID] {
		if row.Status != domain.RedeemCodeStatusUnused || row.Kind != "wallet" ||
			row.AmountMicro == nil || *row.AmountMicro != 2_500_000 || row.PlanID != nil ||
			row.RedeemedByEmail != nil || row.RedeemedAt != nil || row.CodeExpiresAt == nil ||
			row.CodeHint == "" || row.CreatedAt.IsZero() {
			t.Fatalf("expired batch row mismatch: %+v", row)
		}
	}
	var activeRedeemed, activeUnused *domain.RedeemCodeRow
	for i := range byBatch[activeBatch.Batch.ID] {
		row := &byBatch[activeBatch.Batch.ID][i]
		if row.AmountMicro == nil || *row.AmountMicro != 3_500_000 || row.CodeExpiresAt == nil {
			t.Fatalf("active batch row amount/expiry mismatch: %+v", row)
		}
		switch row.Status {
		case domain.RedeemCodeStatusRedeemed:
			activeRedeemed = row
		case domain.RedeemCodeStatusUnused:
			activeUnused = row
		default:
			t.Fatalf("unexpected active batch row status: %+v", row)
		}
	}
	if activeRedeemed == nil || activeUnused == nil || activeRedeemed.RedeemedByEmail == nil ||
		*activeRedeemed.RedeemedByEmail != customer.Email || activeRedeemed.RedeemedAt == nil ||
		activeUnused.RedeemedByEmail != nil || activeUnused.RedeemedAt != nil {
		t.Fatalf("active batch rows mismatch: redeemed=%+v unused=%+v", activeRedeemed, activeUnused)
	}
	neverRow := byBatch[neverBatch.Batch.ID][0]
	if neverRow.Status != domain.RedeemCodeStatusUnused || neverRow.CodeExpiresAt != nil || neverRow.RedeemedAt != nil {
		t.Fatalf("no-expiry row mismatch: %+v", neverRow)
	}
	revokedRow := byBatch[revokedBatch.Batch.ID][0]
	if revokedRow.Status != domain.RedeemCodeStatusRevoked || revokedRow.RedeemedByEmail != nil {
		t.Fatalf("revoked row mismatch: %+v", revokedRow)
	}

	filter := func(query string) domain.RedeemCodePage {
		t.Helper()
		rec := m6APICall(t, srv, http.MethodGet, "/api/v1/admin/redeem-codes?"+query, "", adminTok, "", http.StatusOK)
		var p domain.RedeemCodePage
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatalf("decode filtered page %q: %v", query, err)
		}
		return p
	}
	if p := filter("status=redeemed"); p.Total != 1 || len(p.Items) != 1 ||
		p.Items[0].BatchID != activeBatch.Batch.ID || p.Items[0].RedeemedByEmail == nil ||
		*p.Items[0].RedeemedByEmail != customer.Email {
		t.Fatalf("redeemed filter mismatch: %+v", p)
	}
	if p := filter("status=unused"); p.Total != 4 || len(p.Items) != 4 {
		t.Fatalf("unused filter total=%d len=%d, want 4/4", p.Total, len(p.Items))
	}
	if p := filter("batch_id=" + activeBatch.Batch.ID + "&status=unused"); p.Total != 1 || len(p.Items) != 1 ||
		p.Items[0].Status != domain.RedeemCodeStatusUnused {
		t.Fatalf("combined filter mismatch: %+v", p)
	}
	if p := filter("limit=2&offset=0"); p.Total != 6 || len(p.Items) != 2 {
		t.Fatalf("page 1 mismatch: total=%d len=%d", p.Total, len(p.Items))
	}
	if p := filter("limit=2&offset=4"); p.Total != 6 || len(p.Items) != 2 {
		t.Fatalf("page 3 mismatch: total=%d len=%d", p.Total, len(p.Items))
	}
	if p := filter("limit=2&offset=5"); p.Total != 6 || len(p.Items) != 1 {
		t.Fatalf("last page mismatch: total=%d len=%d", p.Total, len(p.Items))
	}
	for _, query := range []string{"limit=0", "limit=201", "limit=abc", "offset=-1", "offset=abc", "status=bogus"} {
		m6APICall(t, srv, http.MethodGet, "/api/v1/admin/redeem-codes?"+query, "", adminTok, "", http.StatusBadRequest)
	}
	m6APICall(t, srv, http.MethodGet, "/api/v1/admin/redeem-codes", "", "", "", http.StatusUnauthorized)
	m6APICall(t, srv, http.MethodGet, "/api/v1/admin/redeem-codes", "", customerTok, "", http.StatusForbidden)

	// Purge-invalid: admin + CSRF only, revokes only expired unused codes, audited.
	const purgePath = "/api/v1/admin/redeem-codes/purge-invalid"
	m6APICall(t, srv, http.MethodPost, purgePath, "", adminTok, "", http.StatusForbidden)
	m6APICall(t, srv, http.MethodPost, purgePath, "", customerTok, customerCSRF, http.StatusForbidden)
	m6APICall(t, srv, http.MethodPost, purgePath, "", "", "", http.StatusUnauthorized)
	if p := filter("status=unused"); p.Total != 4 {
		t.Fatalf("purge without CSRF mutated rows: %+v", p)
	}
	purgeRec := m6APICall(t, srv, http.MethodPost, purgePath, "", adminTok, adminCSRF, http.StatusOK)
	var purgeBody map[string]any
	if err := json.Unmarshal(purgeRec.Body.Bytes(), &purgeBody); err != nil {
		t.Fatalf("decode purge body: %v", err)
	}
	if len(purgeBody) != 1 || purgeBody["revoked"] != float64(2) {
		t.Fatalf("purge body = %s, want {revoked:2}", purgeRec.Body.String())
	}
	if strings.Contains(purgeRec.Body.String(), "code_hash") {
		t.Fatalf("purge leaked code_hash: %s", purgeRec.Body.String())
	}
	if p := filter("status=revoked"); p.Total != 3 || len(p.Items) != 3 {
		t.Fatalf("after purge revoked total=%d len=%d, want 3/3", p.Total, len(p.Items))
	} else {
		revokedByBatch := map[string]int{}
		for _, row := range p.Items {
			revokedByBatch[row.BatchID]++
		}
		if revokedByBatch[expiredBatch.Batch.ID] != 2 || revokedByBatch[revokedBatch.Batch.ID] != 1 {
			t.Fatalf("after purge revoked batches = %+v", revokedByBatch)
		}
	}
	if p := filter("batch_id=" + expiredBatch.Batch.ID + "&status=unused"); p.Total != 0 {
		t.Fatalf("expired unused rows remained: %+v", p)
	}
	if p := filter("batch_id=" + activeBatch.Batch.ID + "&status=unused"); p.Total != 1 {
		t.Fatalf("future unused row was purged: %+v", p)
	}
	if p := filter("batch_id=" + activeBatch.Batch.ID + "&status=redeemed"); p.Total != 1 {
		t.Fatalf("redeemed row changed: %+v", p)
	}
	if p := filter("batch_id=" + neverBatch.Batch.ID + "&status=unused"); p.Total != 1 {
		t.Fatalf("no-expiry unused row was purged: %+v", p)
	}
	secondRec := m6APICall(t, srv, http.MethodPost, purgePath, "", adminTok, adminCSRF, http.StatusOK)
	purgeBody = nil
	if err := json.Unmarshal(secondRec.Body.Bytes(), &purgeBody); err != nil || purgeBody["revoked"] != float64(0) {
		t.Fatalf("second purge body = %s err=%v", secondRec.Body.String(), err)
	}

	logs, total, err := st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "redeem_codes.purge_invalid", Limit: 10})
	if err != nil || total != 2 || len(logs) != 2 {
		t.Fatalf("purge audits total=%d logs=%+v err=%v", total, logs, err)
	}
	foundRevoked := false
	for _, entry := range logs {
		if entry.ActorID != admin.ID || entry.Target != "redeem_codes" {
			t.Fatalf("purge audit actor/target mismatch: %+v", entry)
		}
		var detail map[string]any
		if err := json.Unmarshal(entry.Detail, &detail); err != nil {
			t.Fatalf("decode purge audit detail: %v", err)
		}
		if detail["revoked"] == float64(2) {
			foundRevoked = true
		}
	}
	if !foundRevoked {
		t.Fatalf("missing purge audit with revoked=2: %+v", logs)
	}
}

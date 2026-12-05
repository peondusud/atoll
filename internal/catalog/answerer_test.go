package catalog

import (
	"database/sql"
	"testing"
)

// An answer to a guard says in its event who gave it, as it came (specs.md §9, §15.6, §25.1): from the command line or
// over the socket, the account and the process, an account of 0 too; over TCP, the request's address; over the socket
// whose kernel said nothing of the peer, how it came alone; and nothing when its caller says nothing, as an answer
// recorded before 2026-12-05. A guard event says none of it.
func TestAGuardAnswerSaysWhoGaveIt(t *testing.T) {
	db, _ := newPool(t)
	ctx := t.Context()
	guard := func(nowNS int64) {
		t.Helper()
		if _, err := db.ExecContext(ctx, "INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'warning', ?, '{\"disk\":\"t1\"}')", nowNS, EventGuard); err != nil {
			t.Fatal(err)
		}
	}
	who := func(kind string) string {
		t.Helper()
		var said string
		err := db.QueryRowContext(ctx, `SELECT COALESCE(json_extract(data, '$.via'), '-') || ' ' || COALESCE(json_extract(data, '$.by_uid'), '-')
			|| ' ' || COALESCE(json_extract(data, '$.by_pid'), '-') || ' ' || COALESCE(json_extract(data, '$.by_addr'), '-')
			FROM events WHERE kind = ? ORDER BY id DESC LIMIT 1`, kind).Scan(&said)
		if err != nil {
			t.Fatal(err)
		}
		return said
	}
	valid := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }

	guard(100)
	if upTo, err := ConfirmGuardBy(ctx, db, "t1", 110, nil, &Answerer{Via: ViaCLI, UID: valid(0), PID: valid(42)}); err != nil || !upTo.Valid {
		t.Fatalf("%+v, %v", upTo, err)
	}
	if got := who(EventGuardConfirm); got != "cli 0 42 -" {
		t.Errorf("a confirm from the command line says %q", got)
	}
	if got := who(EventGuard); got != "- - - -" {
		t.Errorf("a guard event says %q", got)
	}
	guard(120)
	if upTo, err := RejectGuardBy(ctx, db, "t1", 130, nil, &Answerer{Via: ViaTCP, Addr: "192.0.2.1:1234"}); err != nil || !upTo.Valid {
		t.Fatalf("%+v, %v", upTo, err)
	}
	if got := who(EventGuardReject); got != "tcp - - 192.0.2.1:1234" {
		t.Errorf("a reject over TCP says %q", got)
	}
	if err := WriteModifyGuardEvent(ctx, db, "t1", "", 140); err != nil {
		t.Fatal(err)
	}
	if upTo, err := AnswerModifyGuardBy(ctx, db, "t1", EventModifyGuardConfirm, 150, &Answerer{Via: ViaSocket, UID: valid(1000), PID: valid(7)}); err != nil || !upTo.Valid {
		t.Fatalf("%+v, %v", upTo, err)
	}
	if got := who(EventModifyGuardConfirm); got != "socket 1000 7 -" {
		t.Errorf("a confirm over the socket says %q", got)
	}
	if err := WriteModifyGuardEvent(ctx, db, "t1", "", 160); err != nil {
		t.Fatal(err)
	}
	if upTo, err := AnswerModifyGuardBy(ctx, db, "t1", EventModifyGuardReject, 170, &Answerer{Via: ViaSocket}); err != nil || !upTo.Valid {
		t.Fatalf("%+v, %v", upTo, err)
	}
	if got := who(EventModifyGuardReject); got != "socket - - -" {
		t.Errorf("a reject over a socket whose peer the kernel did not say says %q", got)
	}
	if got := who(EventModifyGuard); got != "- - - -" {
		t.Errorf("a modify-guard event says %q", got)
	}
	guard(180)
	if upTo, err := ConfirmGuard(ctx, db, "t1", 190, nil); err != nil || !upTo.Valid {
		t.Fatalf("%+v, %v", upTo, err)
	}
	if got := who(EventGuardConfirm); got != "- - - -" {
		t.Errorf("an answer whose caller says nothing says %q", got)
	}
}

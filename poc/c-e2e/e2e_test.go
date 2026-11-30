package e2e_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

var bg = context.Background()

// enqueue stellt einen Befehl ein, wie es später das Portal im Mandantenkontext tut.
func enqueue(t *testing.T, tenant, device, payload string, ttl time.Duration, status string) string {
	t.Helper()
	var id string
	err := signer.InTx(bg, appPool, []string{tenant}, func(tx pgx.Tx) error {
		return tx.QueryRow(bg, `
			INSERT INTO q.agent_commands (tenant_id, device_id, kind, payload, expires_at, status)
			VALUES ($1, $2, 'echo', $3, clock_timestamp() + $4::interval, $5::q.cmd_status)
			RETURNING id`, tenant, device, payload, ttl.String(), status).Scan(&id)
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type row struct {
	Status     string
	Deliveries int
	Result     map[string]any
}

func cmdRow(t *testing.T, id string) row {
	t.Helper()
	var r row
	var res []byte
	if err := suPool.QueryRow(bg, `SELECT status::text, delivery_attempts, result FROM q.agent_commands WHERE id = $1`, id).
		Scan(&r.Status, &r.Deliveries, &res); err != nil {
		t.Fatal(err)
	}
	if res != nil {
		_ = json.Unmarshal(res, &r.Result)
	}
	return r
}

// waitStatus wartet, bis der Befehl den Status erreicht.
func waitStatus(t *testing.T, id, want string, d time.Duration) row {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		r := cmdRow(t, id)
		if r.Status == want {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("command %s: status %q, want %q", id, r.Status, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func expireCommands(t *testing.T) int {
	t.Helper()
	var n int
	if err := workerPool.QueryRow(bg, `SELECT q.expire_commands()`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func enrolledAgent(t *testing.T, e *env, transport string) (*agentProc, string) {
	t.Helper()
	a := e.runAgent(t, "--token", e.enr.NewToken(tenantA, time.Minute), "--transport", transport)
	device := a.waitFor(t, 15*time.Second, ev("enrolled"))["device"].(string)
	a.waitFor(t, 15*time.Second, ev("connected"))
	return a, device
}

// ---------------------------------------------------------------- Ende-zu-Ende über beide Transporte

func TestEndToEnd(t *testing.T) {
	for _, transport := range []string{"grpc", "ws"} {
		t.Run(transport, func(t *testing.T) {
			e := startEnv(t)
			a, device := enrolledAgent(t, e, transport)

			t.Run("enrollment registers device in tenant from token", func(t *testing.T) {
				var tenant string
				if err := suPool.QueryRow(bg, `SELECT tenant_id::text FROM q.devices WHERE id = $1`, device).Scan(&tenant); err != nil {
					t.Fatal(err)
				}
				if tenant != tenantA {
					t.Fatalf("device registered for tenant %s", tenant)
				}
			})

			t.Run("online: new command is pushed via NOTIFY and completed", func(t *testing.T) {
				start := time.Now()
				id := enqueue(t, tenantA, device, `{"msg":"hello"}`, time.Hour, "queued")
				// PollInterval ist 1 min; Zustellung in < 3 s geht nur über NOTIFY.
				a.waitFor(t, 3*time.Second, evID("executed", id))
				a.waitFor(t, 3*time.Second, evID("acked", id))
				r := waitStatus(t, id, "succeeded", 3*time.Second)
				if r.Deliveries != 1 || !strings.Contains(r.Result["output"].(string), "hello") {
					t.Fatalf("row %+v", r)
				}
				t.Logf("Einstellen bis Ergebnis in DB: %s", time.Since(start).Round(time.Millisecond))
			})

			t.Run("lost result: redelivered on reconnect, executed once", func(t *testing.T) {
				e.hub.DropResultsForTest.Store(true)
				id := enqueue(t, tenantA, device, `{"msg":"once"}`, time.Hour, "queued")
				a.waitFor(t, 3*time.Second, evID("executed", id))
				time.Sleep(200 * time.Millisecond)
				if r := cmdRow(t, id); r.Status != "delivered" {
					t.Fatalf("status %q before reconnect", r.Status)
				}
				e.hub.DropResultsForTest.Store(false)
				e.cutAll()
				a.waitFor(t, 10*time.Second, evID("acked", id))
				r := waitStatus(t, id, "succeeded", 3*time.Second)
				if r.Deliveries != 2 {
					t.Fatalf("delivery_attempts=%d, want 2 (sofortige Neuzustellung nach Reconnect)", r.Deliveries)
				}
				if n := a.count("executed", id); n != 1 {
					t.Fatalf("executed %d times", n)
				}
			})
		})
	}
}

// ---------------------------------------------------------------- Offline: Warteschlange, Ablauf, Abbruch

func TestOfflineQueueExpiryAndCancel(t *testing.T) {
	e := startEnv(t)
	a, device := enrolledAgent(t, e, "grpc")

	e.blockAll(true)
	e.cutAll()
	a.waitFor(t, 5*time.Second, ev("disconnected"))

	keep := enqueue(t, tenantA, device, `{"msg":"keep"}`, time.Hour, "queued")
	short := enqueue(t, tenantA, device, `{"msg":"too late"}`, time.Second, "queued")
	cancelled := enqueue(t, tenantA, device, `{"msg":"cancelled"}`, time.Hour, "cancelled")

	time.Sleep(1500 * time.Millisecond)
	if n := expireCommands(t); n < 1 {
		t.Fatalf("expire_commands changed %d rows", n)
	}
	if r := cmdRow(t, short); r.Status != "expired" {
		t.Fatalf("short-lived command: %q, want expired", r.Status)
	}

	e.blockAll(false)
	a.waitFor(t, 10*time.Second, evID("executed", keep))
	waitStatus(t, keep, "succeeded", 3*time.Second)
	time.Sleep(500 * time.Millisecond)
	for _, id := range []string{short, cancelled} {
		if n := a.count("executed", id) + a.count("rejected_expired", id); n != 0 {
			t.Fatalf("command %s reached the agent %d times", id, n)
		}
	}
	if r := cmdRow(t, cancelled); r.Status != "cancelled" || r.Deliveries != 0 {
		t.Fatalf("cancelled command changed: %+v", r)
	}
}

// ---------------------------------------------------------------- unknown wird durch verspätetes Ergebnis geklärt

func TestUnknownResolvedByLateResult(t *testing.T) {
	e := startEnv(t)
	a, device := enrolledAgent(t, e, "ws")

	e.hub.DropResultsForTest.Store(true)
	id := enqueue(t, tenantA, device, `{"msg":"late"}`, 2*time.Second, "queued")
	a.waitFor(t, 3*time.Second, evID("executed", id))
	time.Sleep(2500 * time.Millisecond)
	expireCommands(t)
	if r := cmdRow(t, id); r.Status != "unknown" {
		t.Fatalf("status %q, want unknown", r.Status)
	}

	e.hub.DropResultsForTest.Store(false)
	e.cutAll()
	a.waitFor(t, 10*time.Second, evID("resync", id))
	a.waitFor(t, 5*time.Second, evID("acked", id))
	r := waitStatus(t, id, "succeeded", 3*time.Second)
	if r.Deliveries != 1 || r.Result["replayed"] != true {
		t.Fatalf("row %+v: abgelaufener Befehl darf nicht neu zugestellt werden", r)
	}
	if n := a.count("executed", id); n != 1 {
		t.Fatalf("executed %d times", n)
	}
}

// ---------------------------------------------------------------- Mandantentrennung im Store

func TestStoreTenantIsolation(t *testing.T) {
	e := startEnv(t)
	bCmd := enqueue(t, tenantB, deviceB, `{"msg":"secret of B"}`, time.Hour, "queued")
	deviceA := "aaaaaaaa-1111-4000-8000-0000000000aa"
	if err := e.store.RegisterDevice(bg, tenantA, deviceA); err != nil {
		t.Fatal(err)
	}

	identities := []pki.Identity{
		{Tenant: tenantA, Device: deviceA}, // eigenes Gerät
		{Tenant: tenantA, Device: deviceB}, // fremdes Gerät mit eigenem Mandanten (unmögliches Zertifikat)
	}
	for _, id := range identities {
		if err := e.store.SessionStarted(bg, id); err != nil {
			t.Fatal(err)
		}
		cmds, err := e.store.Due(bg, id, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cmds {
			if c.Id == bCmd {
				t.Fatalf("identity %+v received tenant B's command", id)
			}
		}
		applied, err := e.store.Result(bg, id, &pb.CommandResult{CommandId: bCmd, Success: true, Output: []byte("forged")})
		if err != nil || applied {
			t.Fatalf("identity %+v: forged result applied=%v err=%v", id, applied, err)
		}
	}
	if r := cmdRow(t, bCmd); r.Status != "queued" || r.Deliveries != 0 || r.Result != nil {
		t.Fatalf("tenant B's command was touched: %+v", r)
	}

	t.Run("enrollment cannot register device for another tenant via RLS", func(t *testing.T) {
		// Store setzt den Kontext auf den Token-Mandanten; ein manipulierter Aufruf
		// mit fremdem Mandanten im Kontext von A ist über die Signatur nicht möglich.
		// Hier prüfen wir die Datenbankschicht direkt: Kontext A, Zeile für B.
		err := signer.InTx(bg, appPool, []string{tenantA}, func(tx pgx.Tx) error {
			_, err := tx.Exec(bg, `INSERT INTO q.devices (tenant_id, id) VALUES ($1, gen_random_uuid())`, tenantB)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "row-level security") {
			t.Fatalf("expected RLS violation, got %v", err)
		}
	})

	t.Run("malformed ids are rejected without database errors", func(t *testing.T) {
		applied, err := e.store.Result(bg, pki.Identity{Tenant: tenantA, Device: deviceA},
			&pb.CommandResult{CommandId: "'; DROP TABLE q.agent_commands; --"})
		if err != nil || applied {
			t.Fatalf("applied=%v err=%v", applied, err)
		}
		if _, err := e.store.Due(bg, pki.Identity{Tenant: "not-a-uuid", Device: deviceA}, 10); err == nil {
			t.Fatal("non-UUID tenant accepted")
		}
	})
}

// Package schemacheck prüft das Datenbankschema gegen die Regeln der
// Mandantentrennung (CLAUDE.md Abschnitt 3, ADR-0022). Die Prüfung läuft nach
// jeder Migration in den Tests und kann mit `daemonica-server db check`
// gegen eine Installation laufen. Jede Regelverletzung ist ein Fehler.
package schemacheck

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Querier ist die Teilmenge von pgx, die die Prüfung braucht.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Violation ist ein Regelverstoß.
type Violation struct {
	Rule   string // kurze Regel-ID, z. B. "rls-force"
	Object string // betroffenes Objekt
	Detail string
}

func (v Violation) String() string { return fmt.Sprintf("[%s] %s: %s", v.Rule, v.Object, v.Detail) }

const (
	appRole    = "daemonica_app"
	workerRole = "daemonica_worker"
	systemRole = "daemonica_system"
	// TenantRoot ist die Mandantentabelle; ihre Mandantenspalte heißt id.
	TenantRoot = "core.tenants"
)

// Schemas, die nicht zur Anwendung gehören.
const excludedSchemas = `('pg_catalog','information_schema','pg_toast','ext','meta')`

// Laufzeitrollen: ohne Mitgliedschaften, ohne Rechte auf Partitionen und ctx.
var runtimeRoles = []string{appRole, workerRole}

// Rollen, die SECURITY-DEFINER-Funktionen besitzen dürfen.
var definerOwners = map[string]bool{"daemonica_ctx": true, "daemonica_system": true, "daemonica_owner": true}

type table struct {
	oid         uint32
	name        string
	col         string // Mandantenspalte ("" = keine)
	rls, force  bool
	isPartition bool
	owner       string
}

// Check führt alle Regeln aus. q muss alle Katalogtabellen lesen können
// (z. B. als daemonica_migrator).
func Check(ctx context.Context, q Querier) ([]Violation, error) {
	var out []Violation
	add := func(rule, obj, format string, args ...any) {
		out = append(out, Violation{Rule: rule, Object: obj, Detail: fmt.Sprintf(format, args...)})
	}

	tables, err := loadTables(ctx, q)
	if err != nil {
		return nil, err
	}
	byOID := map[uint32]*table{}
	for i := range tables {
		byOID[tables[i].oid] = &tables[i]
	}

	// Regel: Mandantentabellen haben ENABLE + FORCE RLS.
	for _, t := range tables {
		if t.col == "" {
			continue
		}
		if !t.rls {
			add("rls-enable", t.name, "Row Level Security ist nicht aktiviert")
		}
		if !t.force {
			add("rls-force", t.name, "FORCE ROW LEVEL SECURITY fehlt")
		}
	}

	// Regel: Policies.
	if err := checkPolicies(ctx, q, byOID, add); err != nil {
		return nil, err
	}
	// Regel: Composite Foreign Keys.
	if err := checkForeignKeys(ctx, q, byOID, add); err != nil {
		return nil, err
	}
	// Regel: Laufzeitrollen haben keine direkten Rechte auf Partitionen und auf ctx.
	for _, t := range tables {
		if t.isPartition || strings.HasPrefix(t.name, "ctx.") {
			for _, role := range runtimeRoles {
				ok, err := hasAnyPrivilege(ctx, q, role, t.oid)
				if err != nil {
					return nil, err
				}
				if ok {
					add("app-privilege", t.name, "%s darf direkt auf diese Tabelle zugreifen", role)
				}
			}
		}
	}
	// Regel: Besitzer sind keine Superuser und haben kein BYPASSRLS.
	if err := checkOwners(ctx, q, add); err != nil {
		return nil, err
	}
	// Regel: Rollenattribute.
	if err := checkRoles(ctx, q, add); err != nil {
		return nil, err
	}
	// Regel: SECURITY-DEFINER-Funktionen.
	if err := checkDefinerFunctions(ctx, q, add); err != nil {
		return nil, err
	}

	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out, nil
}

func loadTables(ctx context.Context, q Querier) ([]table, error) {
	rows, err := q.Query(ctx, `
		SELECT c.oid, n.nspname || '.' || c.relname,
		       CASE WHEN n.nspname || '.' || c.relname = $1 THEN 'id'
		            WHEN EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid
		                         AND a.attname = 'tenant_id' AND NOT a.attisdropped) THEN 'tenant_id'
		            ELSE '' END,
		       c.relrowsecurity, c.relforcerowsecurity, c.relispartition,
		       pg_get_userbyid(c.relowner)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r','p') AND n.nspname NOT IN `+excludedSchemas+`
		  AND n.nspname NOT LIKE 'pg_temp%'
		ORDER BY 2`, TenantRoot)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (table, error) {
		var t table
		err := r.Scan(&t.oid, &t.name, &t.col, &t.rls, &t.force, &t.isPartition, &t.owner)
		return t, err
	})
}

func checkPolicies(ctx context.Context, q Querier, byOID map[uint32]*table, add func(string, string, string, ...any)) error {
	rows, err := q.Query(ctx, `
		SELECT p.polrelid, p.polname, p.polcmd::text, p.polpermissive,
		       ARRAY(SELECT CASE WHEN r = 0 THEN 'public' ELSE pg_get_userbyid(r) END FROM unnest(p.polroles) r),
		       coalesce(pg_get_expr(p.polqual, p.polrelid), ''),
		       coalesce(pg_get_expr(p.polwithcheck, p.polrelid), '')
		FROM pg_policy p`)
	if err != nil {
		return err
	}
	type pol struct {
		rel             uint32
		name, cmd       string
		permissive      bool
		roles           []string
		qual, withCheck string
	}
	pols, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pol, error) {
		var p pol
		err := r.Scan(&p.rel, &p.name, &p.cmd, &p.permissive, &p.roles, &p.qual, &p.withCheck)
		return p, err
	})
	if err != nil {
		return err
	}
	hasIsolation := map[uint32]bool{}
	for _, p := range pols {
		t := byOID[p.rel]
		if t == nil {
			continue
		}
		obj := t.name + " / " + p.name
		if !p.permissive {
			continue // RESTRICTIVE schränkt nur weiter ein.
		}
		if p.name == "tenant_isolation" {
			want := t.col + " = ANY"
			ok := t.col != "" && p.cmd == "*" && len(p.roles) == 1 && p.roles[0] == "public" &&
				strings.Contains(p.qual, want) && strings.Contains(p.qual, "ctx.allowed_tenants()") &&
				strings.Contains(p.withCheck, want) && strings.Contains(p.withCheck, "ctx.allowed_tenants()")
			if !ok {
				add("policy-shape", obj, "tenant_isolation entspricht nicht dem Standard (FOR ALL TO PUBLIC, USING und WITH CHECK über ctx.allowed_tenants() auf %q); USING=%q WITH CHECK=%q", t.col, p.qual, p.withCheck)
				continue
			}
			hasIsolation[p.rel] = true
			continue
		}
		// Jede weitere erweiternde Policy darf nur für die Systemrolle gelten.
		for _, r := range p.roles {
			if r != systemRole {
				add("policy-role", obj, "zusätzliche PERMISSIVE-Policy für Rolle %q; erlaubt nur für %s", r, systemRole)
			}
		}
	}
	for oid, t := range byOID {
		if t.col != "" && !hasIsolation[oid] {
			add("policy-missing", t.name, "Policy tenant_isolation fehlt")
		}
	}
	return nil
}

func checkForeignKeys(ctx context.Context, q Querier, byOID map[uint32]*table, add func(string, string, string, ...any)) error {
	rows, err := q.Query(ctx, `
		SELECT c.conname, c.conrelid, c.confrelid,
		       ARRAY(SELECT a.attname::text FROM unnest(c.conkey) WITH ORDINALITY k(n, i)
		             JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.n ORDER BY k.i),
		       ARRAY(SELECT a.attname::text FROM unnest(c.confkey) WITH ORDINALITY k(n, i)
		             JOIN pg_attribute a ON a.attrelid = c.confrelid AND a.attnum = k.n ORDER BY k.i)
		FROM pg_constraint c WHERE c.contype = 'f' AND c.conparentid = 0`)
	if err != nil {
		return err
	}
	type fk struct {
		name          string
		from, to      uint32
		cols, refCols []string
	}
	fks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (fk, error) {
		var f fk
		err := r.Scan(&f.name, &f.from, &f.to, &f.cols, &f.refCols)
		return f, err
	})
	if err != nil {
		return err
	}
	for _, f := range fks {
		from, to := byOID[f.from], byOID[f.to]
		if from == nil || to == nil {
			continue
		}
		obj := from.name + " / " + f.name
		switch {
		case to.col == "":
			// Verweis auf globale Daten: erlaubt.
		case from.col == "":
			add("fk-global-to-tenant", obj, "globale Tabelle verweist auf mandantengebundene Tabelle %s", to.name)
		default:
			ok := false
			for i := range f.cols {
				if f.cols[i] == from.col && f.refCols[i] == to.col {
					ok = true
				}
			}
			if !ok {
				add("fk-composite", obj, "Fremdschlüssel nach %s enthält nicht (%s → %s); mandantenübergreifende Verweise wären möglich", to.name, from.col, to.col)
			}
		}
	}
	return nil
}

func hasAnyPrivilege(ctx context.Context, q Querier, role string, oid uint32) (bool, error) {
	// Rollen, die (noch) nicht existieren, haben keine Rechte.
	rows, err := q.Query(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)
		THEN has_table_privilege($1, $2::oid, 'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
		ELSE false END`, role, oid)
	if err != nil {
		return false, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowTo[bool])
}

func checkOwners(ctx context.Context, q Querier, add func(string, string, string, ...any)) error {
	rows, err := q.Query(ctx, `
		SELECT n.nspname || '.' || c.relname, r.rolname
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace JOIN pg_roles r ON r.oid = c.relowner
		WHERE c.relkind IN ('r','p','v','m','f') AND n.nspname NOT IN `+excludedSchemas+`
		  AND n.nspname NOT LIKE 'pg_temp%' AND (r.rolsuper OR r.rolbypassrls)`)
	if err != nil {
		return err
	}
	objs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([2]string, error) {
		var o [2]string
		err := r.Scan(&o[0], &o[1])
		return o, err
	})
	if err != nil {
		return err
	}
	for _, o := range objs {
		add("owner-bypass", o[0], "Besitzer %q ist Superuser oder hat BYPASSRLS; RLS greift für ihn (und Views mit seinen Rechten) nicht", o[1])
	}
	return nil
}

func checkRoles(ctx context.Context, q Querier, add func(string, string, string, ...any)) error {
	rows, err := q.Query(ctx, `
		SELECT r.rolname, r.rolsuper, r.rolbypassrls, r.rolcreaterole, r.rolcreatedb,
		       (SELECT count(*) FROM pg_auth_members m WHERE m.member = r.oid)
		FROM pg_roles r WHERE r.rolname LIKE 'daemonica\_%'`)
	if err != nil {
		return err
	}
	type role struct {
		name                                string
		super, bypass, createRole, createDB bool
		memberships                         int64
	}
	roles, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (role, error) {
		var x role
		err := r.Scan(&x.name, &x.super, &x.bypass, &x.createRole, &x.createDB, &x.memberships)
		return x, err
	})
	if err != nil {
		return err
	}
	for _, r := range roles {
		if r.super || r.bypass || r.createRole || r.createDB {
			add("role-attributes", r.name, "zu mächtig: superuser=%v bypassrls=%v createrole=%v createdb=%v", r.super, r.bypass, r.createRole, r.createDB)
		}
		if slices.Contains(runtimeRoles, r.name) && r.memberships != 0 {
			add("role-membership", r.name, "Laufzeitrolle ist Mitglied von %d Rollen; SET ROLE per SQL-Injection wäre möglich", r.memberships)
		}
	}
	return nil
}

func checkDefinerFunctions(ctx context.Context, q Querier, add func(string, string, string, ...any)) error {
	rows, err := q.Query(ctx, `
		SELECT p.oid::regprocedure::text, pg_get_userbyid(p.proowner),
		       coalesce(array_to_string(p.proconfig, ','), ''),
		       EXISTS (SELECT 1 FROM aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a
		               WHERE a.grantee = 0 AND a.privilege_type = 'EXECUTE')
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE p.prosecdef AND n.nspname NOT IN `+excludedSchemas)
	if err != nil {
		return err
	}
	type fn struct {
		name, owner, config string
		public              bool
	}
	fns, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (fn, error) {
		var f fn
		err := r.Scan(&f.name, &f.owner, &f.config, &f.public)
		return f, err
	})
	if err != nil {
		return err
	}
	for _, f := range fns {
		if !definerOwners[f.owner] {
			add("definer-owner", f.name, "SECURITY DEFINER gehört %q; erlaubt sind daemonica_ctx, daemonica_system, daemonica_owner", f.owner)
		}
		if !strings.Contains(f.config, "search_path=pg_catalog, pg_temp") {
			add("definer-search-path", f.name, "SECURITY DEFINER ohne festen search_path (pg_catalog, pg_temp)")
		}
		if f.public {
			add("definer-public", f.name, "EXECUTE ist für PUBLIC erlaubt")
		}
	}
	return nil
}

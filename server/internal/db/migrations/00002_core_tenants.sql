-- +goose Up
-- Mandanten. Wurzel aller mandantengebundenen Daten: Fachtabellen verweisen
-- mit tenant_id auf core.tenants(id).
--
-- Einen neuen Mandanten legt die Anwendung im signierten Kontext an, der die
-- neue ID bereits enthält. Ob der Benutzer Mandanten anlegen darf, entscheidet
-- die Anwendungsautorisierung (M5); RLS stellt sicher, dass nur Zeilen im
-- signierten Kontext geschrieben werden.

SET ROLE daemonica_owner;

CREATE TABLE core.tenants (
    id         uuid PRIMARY KEY,
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT ctx.apply_tenant_rls('core.tenants', 'id');

REVOKE ALL ON core.tenants FROM PUBLIC;
GRANT USAGE ON SCHEMA core TO daemonica_app;
GRANT SELECT, INSERT ON core.tenants TO daemonica_app;
GRANT UPDATE (name, updated_at) ON core.tenants TO daemonica_app;

RESET ROLE;

-- +goose Down
DROP TABLE core.tenants;

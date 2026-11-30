-- +goose Up
-- PoC C Ende-zu-Ende: Ergänzungen für das Agent-Gateway.
-- Baut auf den Migrationen 00001 und 00002 aus poc/c-job-queue auf.

SET ROLE daemonica_owner;

-- Enrollment legt das Gerät im Mandantenkontext an. RLS (WITH CHECK) erzwingt,
-- dass nur der Mandant des Enrollment-Tokens möglich ist.
GRANT INSERT ON q.devices TO daemonica_app;

-- Neue Befehle wecken die Sitzung des Geräts sofort (statt nur per Polling).
-- Die Nachricht enthält nur Mandanten- und Geräte-ID, keinen Befehlsinhalt.
-- Hinweis: LISTEN ist in PostgreSQL nicht rechtegeschützt; jede Rolle mit
-- Datenbankzugang könnte diese IDs mitlesen (R-024).
-- +goose StatementBegin
CREATE FUNCTION q.notify_agent_command() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    PERFORM pg_notify('daemonica_agent_commands', NEW.tenant_id::text || '/' || NEW.device_id::text);
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION q.notify_agent_command() FROM PUBLIC;

CREATE TRIGGER agent_command_notify
    AFTER INSERT ON q.agent_commands
    FOR EACH ROW WHEN (NEW.status = 'queued')
    EXECUTE FUNCTION q.notify_agent_command();

RESET ROLE;

-- +goose Down
SET ROLE daemonica_owner;
DROP TRIGGER agent_command_notify ON q.agent_commands;
DROP FUNCTION q.notify_agent_command();
REVOKE INSERT ON q.devices FROM daemonica_app;
RESET ROLE;

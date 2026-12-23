-- +goose Up

-- Migration 6 is Go code: it makes the tables of the job queue River.

-- cmsy_jobs is the role of the workers of the background jobs.
-- +goose StatementBegin
DO $$
BEGIN
    BEGIN
        CREATE ROLE cmsy_jobs NOLOGIN;
    EXCEPTION WHEN duplicate_object OR unique_violation THEN
        NULL;
    END;
    GRANT cmsy_jobs TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
BEGIN
    GRANT USAGE ON SCHEMA river TO cmsy_rt, cmsy_deploy, cmsy_jobs;
    GRANT USAGE ON SEQUENCE river.river_job_id_seq TO cmsy_rt, cmsy_deploy, cmsy_jobs;

    -- A request adds a job in its own transaction. River writes it with an
    -- upsert that changes only the column kind.
    GRANT SELECT, INSERT, UPDATE (kind) ON river.river_job TO cmsy_rt;

    GRANT SELECT, INSERT, UPDATE, DELETE ON river.river_job TO cmsy_deploy;
    GRANT SELECT, UPDATE ON river.river_queue TO cmsy_deploy;

    GRANT SELECT, INSERT, UPDATE, DELETE ON river.river_job, river.river_leader, river.river_queue TO cmsy_jobs;
    -- For the reindexer of River.
    GRANT MAINTAIN ON river.river_job TO cmsy_jobs;

    -- A tenant sees and makes only its own jobs. Not FORCE: the owner of the
    -- table only migrates, and a data migration of River must see all rows.
    ALTER TABLE river.river_job ENABLE ROW LEVEL SECURITY;
    CREATE POLICY tenant ON river.river_job TO cmsy_rt
        USING (args->>'tenant_id' = current_setting('app.tenant_id'))
        WITH CHECK (args->>'tenant_id' = current_setting('app.tenant_id'));
    CREATE POLICY deployment ON river.river_job TO cmsy_deploy USING (true) WITH CHECK (true);
    CREATE POLICY jobs ON river.river_job TO cmsy_jobs USING (true) WITH CHECK (true);
END
$$;
-- +goose StatementEnd

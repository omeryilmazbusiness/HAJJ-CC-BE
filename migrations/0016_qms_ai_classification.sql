-- M8 AI classification and quarantine retry bookkeeping.
--
-- Triage fields live on qms_issues. ai_jobs is the per-issue queue. The
-- classification history is append-only: the API role may read and insert
-- but never update or delete, so a human correction cannot be rewritten.

-- Quarantine retry: a transient storage outage reschedules a public report
-- instead of rejecting it.
ALTER TABLE qms_issues
    ADD COLUMN verify_attempts integer NOT NULL DEFAULT 0,
    ADD COLUMN verify_next_at  timestamptz,
    ADD CONSTRAINT qms_issues_verify_attempts_check CHECK (verify_attempts >= 0);

-- Triage state. '' means "not set"; the state machine lives in the domain.
ALTER TABLE qms_issues
    ADD COLUMN category             text             NOT NULL DEFAULT '',
    ADD COLUMN triage_severity      text             NOT NULL DEFAULT '',
    ADD COLUMN classification_state text             NOT NULL DEFAULT 'none',
    ADD COLUMN ai_category          text             NOT NULL DEFAULT '',
    ADD COLUMN ai_severity          text             NOT NULL DEFAULT '',
    ADD COLUMN ai_confidence        double precision,
    ADD COLUMN ai_model             text             NOT NULL DEFAULT '',
    ADD CONSTRAINT qms_issues_category_check CHECK (category IN (
        '', 'structure', 'hvac', 'electrical', 'plumbing', 'lighting',
        'furnishing', 'cleanliness', 'safety', 'other')),
    ADD CONSTRAINT qms_issues_ai_category_check CHECK (ai_category IN (
        '', 'structure', 'hvac', 'electrical', 'plumbing', 'lighting',
        'furnishing', 'cleanliness', 'safety', 'other')),
    ADD CONSTRAINT qms_issues_triage_severity_check CHECK (triage_severity IN (
        '', 'low', 'normal', 'high', 'critical')),
    ADD CONSTRAINT qms_issues_ai_severity_check CHECK (ai_severity IN (
        '', 'low', 'normal', 'high', 'critical')),
    ADD CONSTRAINT qms_issues_classification_state_check CHECK (classification_state IN (
        'none', 'queued', 'auto', 'needs_review', 'manual', 'reviewed')),
    ADD CONSTRAINT qms_issues_ai_confidence_check CHECK (
        ai_confidence IS NULL OR ai_confidence BETWEEN 0 AND 1);

CREATE INDEX qms_issues_classification_idx
    ON qms_issues (tenant_id, classification_state, created_at DESC);

-- ai_jobs: one row per issue and kind. Workers claim rows with
-- FOR UPDATE SKIP LOCKED; a crashed worker's claim expires via locked_until.
CREATE TABLE ai_jobs (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL REFERENCES tenants (id),
    issue_id     uuid        NOT NULL,
    kind         text        NOT NULL,
    status       text        NOT NULL,
    attempts     integer     NOT NULL DEFAULT 0,
    max_attempts integer     NOT NULL,
    run_after    timestamptz NOT NULL,
    locked_until timestamptz,
    last_error   text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL,
    completed_at timestamptz,

    CONSTRAINT ai_jobs_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT ai_jobs_issue_kind_key UNIQUE (tenant_id, issue_id, kind),
    CONSTRAINT ai_jobs_issue_fkey FOREIGN KEY (tenant_id, issue_id)
        REFERENCES qms_issues (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT ai_jobs_kind_check CHECK (kind IN ('qms_issue_classification')),
    CONSTRAINT ai_jobs_status_check CHECK (status IN ('queued', 'running', 'succeeded', 'dead')),
    CONSTRAINT ai_jobs_attempts_check CHECK (attempts >= 0 AND max_attempts >= 1)
);

CREATE INDEX ai_jobs_due_idx ON ai_jobs (status, run_after);

SELECT app_enable_tenant_rls('ai_jobs');
GRANT SELECT, INSERT, UPDATE ON ai_jobs TO hajjcc_app;

-- Append-only history of every classification, from AI or from a person.
CREATE TABLE qms_issue_classifications (
    id         uuid             PRIMARY KEY,
    tenant_id  uuid             NOT NULL REFERENCES tenants (id),
    issue_id   uuid             NOT NULL,
    source     text             NOT NULL,
    category   text             NOT NULL,
    severity   text             NOT NULL,
    confidence double precision,
    model      text             NOT NULL DEFAULT '',
    note       text             NOT NULL DEFAULT '',
    actor_id   uuid,
    created_at timestamptz      NOT NULL,

    CONSTRAINT qms_issue_classifications_issue_fkey FOREIGN KEY (tenant_id, issue_id)
        REFERENCES qms_issues (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT qms_issue_classifications_actor_fkey FOREIGN KEY (tenant_id, actor_id)
        REFERENCES users (tenant_id, id),
    CONSTRAINT qms_issue_classifications_source_check CHECK (source IN ('ai', 'human')),
    CONSTRAINT qms_issue_classifications_category_check CHECK (category IN (
        'structure', 'hvac', 'electrical', 'plumbing', 'lighting',
        'furnishing', 'cleanliness', 'safety', 'other')),
    CONSTRAINT qms_issue_classifications_severity_check CHECK (severity IN (
        'low', 'normal', 'high', 'critical')),
    CONSTRAINT qms_issue_classifications_confidence_check CHECK (
        confidence IS NULL OR confidence BETWEEN 0 AND 1),
    CONSTRAINT qms_issue_classifications_actor_check CHECK ((source = 'ai') = (actor_id IS NULL))
);

CREATE INDEX qms_issue_classifications_issue_idx
    ON qms_issue_classifications (tenant_id, issue_id, created_at, id);

SELECT app_enable_tenant_rls('qms_issue_classifications');
GRANT SELECT, INSERT ON qms_issue_classifications TO hajjcc_app;

-- Per-tenant AI settings. A missing row means the defaults apply.
CREATE TABLE qms_classification_settings (
    tenant_id            uuid             PRIMARY KEY REFERENCES tenants (id),
    confidence_threshold double precision NOT NULL DEFAULT 0.80,
    ai_enabled           boolean          NOT NULL DEFAULT true,
    updated_at           timestamptz      NOT NULL,

    CONSTRAINT qms_classification_settings_threshold_check CHECK (
        confidence_threshold BETWEEN 0 AND 1)
);

SELECT app_enable_tenant_rls('qms_classification_settings');
GRANT SELECT, INSERT, UPDATE ON qms_classification_settings TO hajjcc_app;

-- Usage per tenant and month, for billing. Counts are incremented per run.
CREATE TABLE ai_usage (
    tenant_id   uuid    NOT NULL REFERENCES tenants (id),
    usage_month date    NOT NULL,
    calls       integer NOT NULL DEFAULT 0,
    succeeded   integer NOT NULL DEFAULT 0,
    failed      integer NOT NULL DEFAULT 0,

    PRIMARY KEY (tenant_id, usage_month),
    CONSTRAINT ai_usage_counts_check CHECK (
        calls >= 0 AND succeeded >= 0 AND failed >= 0 AND succeeded + failed = calls)
);

SELECT app_enable_tenant_rls('ai_usage');
GRANT SELECT, INSERT, UPDATE ON ai_usage TO hajjcc_app;

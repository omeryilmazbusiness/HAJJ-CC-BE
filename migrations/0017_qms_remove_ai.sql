-- Removes the AI classification pieces added by 0016. Classification by a
-- person (category, triage severity, history) stays. 0016 is already applied
-- and must not be edited, so this migration moves the schema forward.

-- The AI queue, its usage meter and its settings go away entirely.
DROP TABLE IF EXISTS ai_jobs;
DROP TABLE IF EXISTS ai_usage;
DROP TABLE IF EXISTS qms_classification_settings;

-- Issues waiting on AI go back to a person. Human decisions are untouched.
UPDATE qms_issues
   SET classification_state = 'manual', category = '', triage_severity = ''
 WHERE classification_state IN ('queued', 'auto', 'needs_review');

ALTER TABLE qms_issues
    DROP CONSTRAINT IF EXISTS qms_issues_classification_state_check,
    DROP CONSTRAINT IF EXISTS qms_issues_ai_confidence_check,
    DROP CONSTRAINT IF EXISTS qms_issues_ai_category_check,
    DROP CONSTRAINT IF EXISTS qms_issues_ai_severity_check;

ALTER TABLE qms_issues
    DROP COLUMN IF EXISTS ai_category,
    DROP COLUMN IF EXISTS ai_severity,
    DROP COLUMN IF EXISTS ai_confidence,
    DROP COLUMN IF EXISTS ai_model;

ALTER TABLE qms_issues
    ADD CONSTRAINT qms_issues_classification_state_check CHECK (classification_state IN (
        'none', 'manual', 'reviewed'));

-- History keeps only human decisions, so the AI-only columns and rows go.
DELETE FROM qms_issue_classifications WHERE source = 'ai';

ALTER TABLE qms_issue_classifications
    DROP CONSTRAINT IF EXISTS qms_issue_classifications_actor_check,
    DROP CONSTRAINT IF EXISTS qms_issue_classifications_source_check,
    DROP CONSTRAINT IF EXISTS qms_issue_classifications_confidence_check,
    DROP COLUMN IF EXISTS confidence,
    DROP COLUMN IF EXISTS model;

ALTER TABLE qms_issue_classifications
    ALTER COLUMN actor_id SET NOT NULL,
    ADD CONSTRAINT qms_issue_classifications_source_check CHECK (source IN ('human'));

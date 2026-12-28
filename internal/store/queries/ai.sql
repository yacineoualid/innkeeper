-- SPDX-License-Identifier: AGPL-3.0-only
-- AI for the one who runs the servers (ADR-0042).

-- name: GetAiSettings :one
SELECT * FROM ai_settings;

-- name: LockAiSettings :one
SELECT * FROM ai_settings FOR UPDATE;

-- name: SaveAiSettings :exec
UPDATE ai_settings SET provider = @provider, base_url = @base_url, model = @model, input_price = @input_price,
    output_price = @output_price, monthly_budget = @monthly_budget, send_people = @send_people;

-- name: SaveAiUses :exec
UPDATE ai_settings SET at_desk = @at_desk, first_look = @first_look, shop_names = @shop_names, own_share = @own_share, writing = @writing,
    allowed_provider = @allowed_provider, allowed_base_url = @allowed_base_url, allowed_at = sqlc.narg('allowed_at'), allowed_by = @allowed_by;

-- name: AiSpentByItself :one
SELECT COALESCE(sum(cost), 0)::bigint FROM ai_questions WHERE at >= @since AND by_itself;

-- name: AiSpent :one
SELECT COALESCE(sum(cost), 0)::bigint FROM ai_questions WHERE at >= @since;

-- name: AddAiQuestion :exec
INSERT INTO ai_questions (id, conversation_id, user_id, kind, at, provider, model, about, ticket_id, by_itself)
VALUES (@id, @conversation_id, sqlc.narg('user_id'), @kind, @at, @provider, @model, @about, sqlc.narg('ticket_id'), @by_itself);

-- name: PutAsideForAi :exec
UPDATE ai_questions SET cost = cost + @amount WHERE id = @id;

-- name: EndAiRound :exec
-- If the ticket was deleted in the meantime, no word comes after it.
UPDATE ai_questions SET cost = GREATEST(cost + @difference::bigint, 0), rounds = rounds + 1, tokens_read = tokens_read + @tokens_read,
    tokens_written = tokens_written + @tokens_written, exchange = CASE WHEN forgotten THEN exchange ELSE exchange || @exchange::jsonb END
WHERE id = @id;

-- name: EndAiQuestion :exec
UPDATE ai_questions SET state = @state, problem = @problem WHERE id = @id AND state = 'open';

-- name: EndOpenAiQuestions :exec
-- What was open when the control plane stopped. What was put aside for it stays spent.
UPDATE ai_questions SET state = 'failed', problem = @problem WHERE state = 'open';

-- name: ForgetAiQuestions :execrows
DELETE FROM ai_questions WHERE at < @before;

-- name: ListAiQuestions :many
SELECT a.id, a.conversation_id, a.kind, a.state, a.at, a.provider, a.model, a.about, a.rounds, a.tokens_read, a.tokens_written, a.cost, a.problem,
    a.ticket_id, a.by_itself, a.forgotten, COALESCE(t.number, '')::text AS ticket_number, COALESCE(NULLIF(u.name, ''), u.email, '')::text AS by_name
FROM ai_questions a
LEFT JOIN users u ON u.id = a.user_id
LEFT JOIN tickets t ON t.id = a.ticket_id
WHERE sqlc.narg('before')::uuid IS NULL OR (a.at, a.id) < (SELECT b.at, b.id FROM ai_questions b WHERE b.id = sqlc.narg('before'))
ORDER BY a.at DESC, a.id DESC
LIMIT @most;

-- name: GetAiQuestion :one
SELECT a.id, a.conversation_id, a.kind, a.state, a.at, a.provider, a.model, a.about, a.rounds, a.tokens_read, a.tokens_written, a.cost, a.problem,
    a.exchange, a.ticket_id, a.by_itself, a.forgotten, COALESCE(t.number, '')::text AS ticket_number, COALESCE(NULLIF(u.name, ''), u.email, '')::text AS by_name
FROM ai_questions a
LEFT JOIN users u ON u.id = a.user_id
LEFT JOIN tickets t ON t.id = a.ticket_id
WHERE a.id = @id;

-- name: GetAiAdvice :one
SELECT * FROM ai_advice;

-- name: SaveAiAdvice :exec
INSERT INTO ai_advice (advice, at, model, answer) VALUES (@advice, @at, @model, @answer)
ON CONFLICT (only_one) DO UPDATE SET advice = EXCLUDED.advice, at = EXCLUDED.at, model = EXCLUDED.model, answer = EXCLUDED.answer;

-- name: AiTicket :one
-- A ticket, and what whoever reads the answer may see of the panel: all of the customer's, or, if somebody
-- among them is only let into the ticket's project, that project alone.
SELECT sqlc.embed(t), COALESCE(o.name, '')::text AS customer_name, EXISTS (
    SELECT 1 FROM ticket_people p JOIN ticket_readers r ON r.ticket_id = p.ticket_id AND r.user_id = p.user_id
    WHERE p.ticket_id = t.id AND NOT EXISTS (SELECT 1 FROM memberships m WHERE m.organization_id = t.customer_id AND m.user_id = p.user_id)
)::boolean AS guests
FROM tickets t LEFT JOIN organizations o ON o.id = t.customer_id
WHERE t.id = (SELECT COALESCE(x.joined_into, x.id) FROM tickets x WHERE x.id = @id);

-- name: AiTicketMessages :many
-- What whoever reads the answer reads, too: no notes, and nothing that is hidden from them. Of a ticket that is
-- nobody's, what those wrote who get the answer.
SELECT m.kind, m.name, m.body, m.at, m.too_large, m.had_secret, ARRAY(SELECT f.name FROM ticket_files f WHERE f.message_id = m.id ORDER BY f.position)::text[] AS files
FROM ticket_messages m JOIN tickets t ON t.id = m.ticket_id
WHERE m.ticket_id = @ticket_id AND m.kind <> 'note'
    AND (NOT m.hidden OR t.customer_id IS NULL AND EXISTS (SELECT 1 FROM ticket_writers w WHERE w.ticket_id = t.id AND w.email = lower(m.sender)))
ORDER BY m.position;

-- name: AiTheirNames :many
-- The domains of a customer, or of one of its projects.
SELECT d.name::text FROM site_domains d JOIN sites s ON s.id = d.site_id JOIN hosting_accounts a ON a.id = s.account_id
WHERE a.customer_id = @customer_id::uuid AND (sqlc.narg('project_id')::uuid IS NULL OR a.id = sqlc.narg('project_id'))
UNION
SELECT z.name FROM zones z JOIN hosting_accounts a ON a.id = z.account_id
WHERE a.customer_id = @customer_id::uuid AND (sqlc.narg('project_id')::uuid IS NULL OR a.id = sqlc.narg('project_id'))
UNION
SELECT m.name FROM mail_domains m JOIN hosting_accounts a ON a.id = m.account_id
WHERE a.customer_id = @customer_id::uuid AND (sqlc.narg('project_id')::uuid IS NULL OR a.id = sqlc.narg('project_id'))
UNION
SELECT o.name FROM domains o WHERE o.customer_id = @customer_id::uuid AND sqlc.narg('project_id')::uuid IS NULL;

-- name: SaveAiDraft :exec
INSERT INTO ai_drafts (ticket_id, user_id, body, at) VALUES (@ticket_id, @user_id, @body, @now);

-- name: TakeAiDraft :one
DELETE FROM ai_drafts WHERE ticket_id = @ticket_id AND user_id = @user_id RETURNING body;

-- name: DeleteOldAiDrafts :execrows
DELETE FROM ai_drafts WHERE at < @before;

-- name: CountAiDrafts :exec
INSERT INTO ai_draft_outcomes (month, outcome, drafts) VALUES (@month, @outcome, @drafts)
ON CONFLICT (month, outcome) DO UPDATE SET drafts = ai_draft_outcomes.drafts + EXCLUDED.drafts;

-- name: AiDraftOutcomes :many
SELECT outcome, sum(drafts)::integer AS drafts FROM ai_draft_outcomes WHERE month >= @since GROUP BY outcome;

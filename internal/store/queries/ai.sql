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
UPDATE ai_settings SET at_desk = @at_desk, first_look = @first_look, shop_names = @shop_names, own_share = @own_share,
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

-- SPDX-License-Identifier: AGPL-3.0-only
-- AI for the one who runs the servers (ADR-0042).

-- name: GetAiSettings :one
SELECT * FROM ai_settings;

-- name: LockAiSettings :one
SELECT * FROM ai_settings FOR UPDATE;

-- name: SaveAiSettings :exec
UPDATE ai_settings SET provider = @provider, base_url = @base_url, model = @model, input_price = @input_price,
    output_price = @output_price, monthly_budget = @monthly_budget, send_people = @send_people;

-- name: AiSpent :one
SELECT COALESCE(sum(cost), 0)::bigint FROM ai_questions WHERE at >= @since;

-- name: AddAiQuestion :exec
INSERT INTO ai_questions (id, conversation_id, user_id, kind, at, provider, model, about)
VALUES (@id, @conversation_id, @user_id, @kind, @at, @provider, @model, @about);

-- name: PutAsideForAi :exec
UPDATE ai_questions SET cost = cost + @amount WHERE id = @id;

-- name: EndAiRound :exec
UPDATE ai_questions SET cost = GREATEST(cost + @difference::bigint, 0), rounds = rounds + 1, tokens_read = tokens_read + @tokens_read,
    tokens_written = tokens_written + @tokens_written, exchange = exchange || @exchange::jsonb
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
    COALESCE(NULLIF(u.name, ''), u.email, '')::text AS by_name
FROM ai_questions a
LEFT JOIN users u ON u.id = a.user_id
WHERE sqlc.narg('before')::uuid IS NULL OR (a.at, a.id) < (SELECT b.at, b.id FROM ai_questions b WHERE b.id = sqlc.narg('before'))
ORDER BY a.at DESC, a.id DESC
LIMIT @most;

-- name: GetAiQuestion :one
SELECT a.id, a.conversation_id, a.kind, a.state, a.at, a.provider, a.model, a.about, a.rounds, a.tokens_read, a.tokens_written, a.cost, a.problem,
    a.exchange, COALESCE(NULLIF(u.name, ''), u.email, '')::text AS by_name
FROM ai_questions a
LEFT JOIN users u ON u.id = a.user_id
WHERE a.id = @id;

-- name: GetAiAdvice :one
SELECT * FROM ai_advice;

-- name: SaveAiAdvice :exec
INSERT INTO ai_advice (advice, at, model, answer) VALUES (@advice, @at, @model, @answer)
ON CONFLICT (only_one) DO UPDATE SET advice = EXCLUDED.advice, at = EXCLUDED.at, model = EXCLUDED.model, answer = EXCLUDED.answer;

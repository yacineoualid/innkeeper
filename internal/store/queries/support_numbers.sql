-- SPDX-License-Identifier: AGPL-3.0-only
-- How the support desk does, for the team and not for each person (ADR-0058).

-- name: SupportByMonth :many
-- Tickets by the month in which they began, or all as one, which is in the month since which they
-- are read. The first message says who began it. One that was joined into another has no messages any
-- more, so it is not among them, and neither is what a reseller answers.
SELECT (CASE WHEN @whole::boolean THEN @since::date ELSE date_trunc('month', t.created_at AT TIME ZONE 'UTC')::date END)::date AS month,
    count(*) FILTER (WHERE f.kind <> 'staff') AS asked,
    count(*) FILTER (WHERE f.kind <> 'staff' AND f.sender <> '') AS by_email,
    count(*) FILTER (WHERE f.kind <> 'staff' AND t.topic = 'trouble') AS trouble,
    count(*) FILTER (WHERE f.kind <> 'staff' AND t.topic = 'billing') AS billing,
    count(*) FILTER (WHERE f.kind <> 'staff' AND t.topic = 'other') AS other,
    count(*) FILTER (WHERE f.kind = 'staff') AS written,
    count(*) FILTER (WHERE f.kind <> 'staff' AND t.first_answer_at IS NOT NULL) AS answered,
    count(*) FILTER (WHERE f.kind <> 'staff' AND t.first_answer_at IS NULL AND t.state = 'open') AS waiting,
    coalesce(percentile_disc(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM t.first_answer_at - t.created_at)) FILTER (WHERE f.kind <> 'staff'), 0)::bigint AS half_answered,
    coalesce(percentile_disc(0.9) WITHIN GROUP (ORDER BY extract(epoch FROM t.first_answer_at - t.created_at)) FILTER (WHERE f.kind <> 'staff'), 0)::bigint AS most_answered,
    coalesce(percentile_disc(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM l.at - t.created_at)) FILTER (WHERE f.kind <> 'staff' AND t.state = 'closed'), 0)::bigint AS half_done,
    count(*) FILTER (WHERE f.kind <> 'staff' AND t.helped) AS helped,
    count(*) FILTER (WHERE f.kind <> 'staff' AND NOT t.helped) AS not_helped
FROM tickets t
JOIN LATERAL (SELECT m.kind, m.sender FROM ticket_messages m WHERE m.ticket_id = t.id ORDER BY m.position LIMIT 1) f ON true
LEFT JOIN LATERAL (SELECT max(m.at) AS at FROM ticket_messages m WHERE m.ticket_id = t.id AND m.kind = 'staff') l ON true
WHERE t.created_at >= @since::date AND t.reseller_id IS NULL
GROUP BY 1 ORDER BY 1;

-- name: DraftsByMonth :many
SELECT * FROM ai_draft_outcomes;

-- Wake-ups are one-time boops now: pending wake-ups become once-boops (an overdue one fires right after start, as
-- it did as a wake-up), then the wakeup table goes away. The wakeup id is a ULID, so it is reused as the boop id.
INSERT INTO boop(id, name, agent_id, source, config, prompt, enabled, next_fire_at, created_at)
  SELECT w.id, 'Wake-up', w.agent_id, 'schedule', '{"kind":"once","at":' || w.at || '}', w.note, 1, MAX(w.at, 1), w.at
  FROM wakeup w JOIN agent a ON a.id = w.agent_id
  WHERE w.done = 0;
DROP TABLE wakeup;

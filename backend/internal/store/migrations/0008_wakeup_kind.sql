-- Standing "boop on node start" wake-ups: kind 'on_start' fires at every node start and is never marked done by firing.
ALTER TABLE wakeup ADD COLUMN kind TEXT NOT NULL DEFAULT 'once';

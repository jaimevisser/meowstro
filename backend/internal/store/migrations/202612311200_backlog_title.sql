-- Backlog items get a one-line title next to their text (the board card shows the title; the text is the details).
-- Existing rows: the title is the first non-blank line of the text, trimmed, at most 80 characters; text is unchanged.
ALTER TABLE backlog_item ADD COLUMN title TEXT NOT NULL DEFAULT '';
UPDATE backlog_item SET title = substr(trim(
    CASE WHEN instr(ltrim(text, ' ' || char(9) || char(10) || char(13)), char(10)) > 0
      THEN substr(ltrim(text, ' ' || char(9) || char(10) || char(13)), 1, instr(ltrim(text, ' ' || char(9) || char(10) || char(13)), char(10)) - 1)
      ELSE ltrim(text, ' ' || char(9) || char(10) || char(13)) END,
    ' ' || char(9) || char(13)), 1, 80);

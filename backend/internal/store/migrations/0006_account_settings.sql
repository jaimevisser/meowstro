-- Provider accounts get free-form settings (the local model account keeps its model and idle timeout here).
ALTER TABLE provider_account ADD COLUMN settings TEXT NOT NULL DEFAULT '{}';

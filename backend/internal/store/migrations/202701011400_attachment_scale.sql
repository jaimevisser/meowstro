-- Downscaled uploads: the attachment row records the original and the stored pixel size and the original byte
-- size (size is the stored byte size). 0 = unknown (not an image, or stored before this migration).
ALTER TABLE attachment ADD COLUMN width INTEGER NOT NULL DEFAULT 0;
ALTER TABLE attachment ADD COLUMN height INTEGER NOT NULL DEFAULT 0;
ALTER TABLE attachment ADD COLUMN orig_width INTEGER NOT NULL DEFAULT 0;
ALTER TABLE attachment ADD COLUMN orig_height INTEGER NOT NULL DEFAULT 0;
ALTER TABLE attachment ADD COLUMN orig_size INTEGER NOT NULL DEFAULT 0;

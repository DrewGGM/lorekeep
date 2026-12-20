-- A filler turn (evaluation plan, section 3) never calls the model, so its
-- times and tokens are left out of latency, token and action figures.
ALTER TABLE trace ADD COLUMN filler INTEGER NOT NULL DEFAULT 0 CHECK (filler IN (0, 1));

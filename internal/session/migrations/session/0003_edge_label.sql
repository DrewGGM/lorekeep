-- What the source calls the destination on a kin or role edge, such as
-- brother-in-law or cordwright (architecture section 10); empty on trust
-- and knows edges.
ALTER TABLE edge ADD COLUMN label TEXT NOT NULL DEFAULT '';

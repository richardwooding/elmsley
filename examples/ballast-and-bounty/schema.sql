-- The Guild ledger in Postgres (the guild-ledger source), for a shared
-- high-score table. Not needed to play: without elmsley.yaml the game runs
-- on seed/ data in memory. camelCase columns are quoted, as Elmsley expects.
CREATE TABLE captains (
  id          serial PRIMARY KEY,
  captain     text NOT NULL,
  score       numeric NOT NULL,
  outcome     text NOT NULL,
  days        integer,
  "playedOn"  date
);

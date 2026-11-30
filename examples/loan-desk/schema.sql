-- Tables for running the loan desk against Postgres (the kit-db source).
-- Not needed for seed data. camelCase columns are quoted, as Elmsley expects.
CREATE TABLE items (
  tag        text PRIMARY KEY,
  name       text NOT NULL,
  category   text NOT NULL,
  serial     text,
  status     text NOT NULL DEFAULT 'available',
  location   text,
  "maxDays"  integer NOT NULL DEFAULT 14,
  value      numeric,
  notes      text
);

CREATE TABLE loans (
  id                serial PRIMARY KEY,
  "itemTag"         text NOT NULL REFERENCES items(tag),
  "itemName"        text,
  category          text,
  borrower          text NOT NULL,
  "borrowerEmail"   text NOT NULL,
  team              text,
  "loanedOn"        date NOT NULL,
  "dueDate"         date NOT NULL,
  "returnedOn"      date,
  status            text NOT NULL DEFAULT 'out',
  "returnCondition" text,
  reminders         integer DEFAULT 0,
  "lastReminder"    date,
  extensions        integer DEFAULT 0,
  notes             text
);

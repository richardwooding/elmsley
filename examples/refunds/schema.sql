-- Postgres schema and sample data for the refunds example.
--   psql "$BILLING_DB_URL" -f examples/refunds/schema.sql
-- Column names match the background's fields, so camelCase names are quoted.

DROP TABLE IF EXISTS refund_requests;

CREATE TABLE refund_requests (
  id              serial PRIMARY KEY,
  "customerId"    integer,
  "customerEmail" text,
  "orderId"       integer,
  amount          numeric(10, 2) NOT NULL,
  status          text NOT NULL DEFAULT 'pending',
  reason          text,
  "paymentRef"    text,
  "approvedBy"    text,
  "createdAt"     date NOT NULL DEFAULT current_date
);

INSERT INTO refund_requests (id, "customerId", "customerEmail", "orderId", amount, status, reason, "paymentRef", "approvedBy", "createdAt") VALUES
  (1, 101, 'ada@example.com',    5001, 120.00, 'pending',  'Arrived damaged.',               NULL,       NULL,              '2026-11-20'),
  (2, 102, 'grace@example.com',  5002, 640.00, 'pending',  'Wrong size, returned unopened.', NULL,       NULL,              '2026-11-22'),
  (3, 103, 'edsger@example.com', 5003,  45.50, 'approved', 'Late delivery.',                 'pay_8812', 'ops@example.com', '2026-11-18'),
  (4, 101, 'ada@example.com',    5004,  89.00, 'pending',  'Duplicate charge.',              NULL,       NULL,              '2026-11-25');

SELECT setval('refund_requests_id_seq', 4);

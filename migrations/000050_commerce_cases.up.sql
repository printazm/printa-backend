CREATE TABLE commerce_cases (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 order_id uuid NOT NULL REFERENCES orders(id),
 kind text NOT NULL CHECK(kind IN ('REFUND','DISPUTE')),
 transaction_id uuid,
 source text NOT NULL CHECK(source IN ('PAYMENT','POS','ORDER')),
 status text NOT NULL DEFAULT 'OPEN' CHECK(status IN ('OPEN','APPROVED','REJECTED','RESOLVED','REFUNDED')),
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((kind='DISPUTE' AND source='ORDER' AND transaction_id IS NULL) OR
 (kind='REFUND' AND source IN ('POS','PAYMENT') AND transaction_id IS NOT NULL))
);
CREATE UNIQUE INDEX commerce_one_refund ON commerce_cases(source,transaction_id) WHERE kind='REFUND' AND status <> 'REJECTED';
CREATE UNIQUE INDEX commerce_one_dispute ON commerce_cases(order_id) WHERE kind='DISPUTE' AND status='OPEN';
CREATE TABLE commerce_events (
 id bigserial PRIMARY KEY, case_id uuid NOT NULL REFERENCES commerce_cases(id),
 actor_id uuid NOT NULL REFERENCES users(id), actor_role text NOT NULL,
 action text NOT NULL, note text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commerce_case_events ON commerce_events(case_id,id);
CREATE INDEX commerce_order ON commerce_cases(order_id);
CREATE UNIQUE INDEX commerce_receipt ON commerce_events(lower(trim(note))) WHERE action='REFUNDED';
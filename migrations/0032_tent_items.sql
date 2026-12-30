-- What stands in a tent and how much of it: sofa beds, carpet in m², sockets.
-- site_assets are the single things among them that carry a QR sticker.
-- The words for the items are those of the screens; a new one needs no change
-- here.

CREATE TABLE tent_items (
    tenant_id uuid    NOT NULL,
    tent_id   uuid    NOT NULL,
    item      text    NOT NULL CHECK (item ~ '^[a-z][a-z0-9_]{0,39}$'),
    quantity  integer NOT NULL CHECK (quantity BETWEEN 1 AND 10000000),

    CONSTRAINT tent_items_pkey PRIMARY KEY (tent_id, item),
    CONSTRAINT tent_items_tent_fkey FOREIGN KEY (tenant_id, tent_id)
        REFERENCES tents (tenant_id, id) ON DELETE CASCADE
);

SELECT app_enable_tenant_rls('tent_items');
GRANT SELECT, INSERT, UPDATE, DELETE ON tent_items TO hajjcc_app;

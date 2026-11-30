-- Local development only: the login role the API connects with.
--
-- hajjcc_app is the group role that migrations grant privileges to;
-- hajjcc_api is a plain, non-superuser member of it. In production an
-- operator creates the login role with a real secret.
CREATE ROLE hajjcc_app NOLOGIN;
CREATE ROLE hajjcc_api LOGIN PASSWORD 'hajjcc_api' IN ROLE hajjcc_app;

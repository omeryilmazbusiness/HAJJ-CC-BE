-- What the documents of the season say about a camp: how many pilgrims it is
-- planned for, how many places it officially has, its ground. 0 and '' mean
-- "not known". A camp stands once per sector, so Arafat and Mina each keep
-- their own row.
ALTER TABLE camps
    ADD COLUMN planned_pilgrims integer NOT NULL DEFAULT 0 CHECK (planned_pilgrims BETWEEN 0 AND 1000000),
    ADD COLUMN official_places  integer NOT NULL DEFAULT 0 CHECK (official_places BETWEEN 0 AND 1000000),
    ADD COLUMN package_class    integer NOT NULL DEFAULT 0 CHECK (package_class BETWEEN 0 AND 3),
    ADD COLUMN ground_m2        integer NOT NULL DEFAULT 0 CHECK (ground_m2 BETWEEN 0 AND 10000000),
    ADD COLUMN square           text    NOT NULL DEFAULT '' CHECK (char_length(square) <= 20),
    ADD COLUMN transport        text    NOT NULL DEFAULT '' CHECK (transport IN ('', 'regular', 'shuttle')),
    ADD COLUMN built_by         text    NOT NULL DEFAULT '' CHECK (built_by IN ('', 'kidana', 'contractor')),
    ADD COLUMN handover_paper   boolean NOT NULL DEFAULT false;

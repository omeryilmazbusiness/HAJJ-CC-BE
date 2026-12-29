-- A camp is known by a number such as 12/204, stored without the slash:
-- 12204. Seven of the camps of Hajj 2027 need five digits.
ALTER TABLE camps
    DROP CONSTRAINT camps_number_check,
    ADD CONSTRAINT camps_number_check CHECK (number BETWEEN 1 AND 99999);

-- Where the logo of a contractor stands in the object storage; '' means
-- "none". Only the API writes it: always a square PNG that the API made
-- itself from what was sent.
ALTER TABLE contractors
    ADD COLUMN logo_key text NOT NULL DEFAULT '' CHECK (char_length(logo_key) <= 300);

-- Where the profile photo of a person stands in the object storage; '' means
-- "none". Only the API writes it: always a square JPEG that the API made
-- itself from what was sent.
ALTER TABLE users
    ADD COLUMN photo_key text NOT NULL DEFAULT '' CHECK (char_length(photo_key) <= 300);

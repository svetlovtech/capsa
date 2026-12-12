-- A token is made for an account, and it is never above the account's rights: user_id names the account in the
-- row, and a token's rights are cut to what the account holds where the token is read. Absent — NULL, the
-- default — is the installation's token, bound to no account: every token is one before this migration, and no
-- row is written for one. A deleted account takes its tokens with it, as it takes its grants: a token never
-- stands as the installation's because its account is gone.
ALTER TABLE tokens ADD COLUMN user_id text COLLATE "C" REFERENCES users (id) ON DELETE CASCADE;
COMMENT ON COLUMN tokens.user_id IS 'The account a token is made for, by id. NULL: the installation''s token, bound to no account and cut by none.';

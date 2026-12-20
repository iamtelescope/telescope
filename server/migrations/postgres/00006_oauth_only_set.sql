-- +goose Up
-- telescopectl login --read-only asks for one set of permissions and no
-- other: the consent screen offers only it, and an approval with another set
-- is refused. NULL means every set of the client is offered.
ALTER TABLE oauth_authorization_requests
    ADD COLUMN only_set TEXT NULL;
ALTER TABLE oauth_device_requests
    ADD COLUMN only_set TEXT NULL;

-- +goose Down
ALTER TABLE oauth_device_requests DROP COLUMN only_set;
ALTER TABLE oauth_authorization_requests DROP COLUMN only_set;

-- Each MK601 is owned by a single controller. Links are controller -> relay.
CREATE UNIQUE INDEX relay_owner ON device_links (target_device_id);
CREATE TABLE relay_settings (
    relay_id integer PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
    ip inet NOT NULL CHECK (family(ip) = 4 AND masklen(ip) = 32),
    local_key text NOT NULL CHECK (octet_length(local_key) = 16)
);

-- A controller Last Will must override its relays' retained online messages.
CREATE VIEW relay_states AS
SELECT s.device_guid, s.is_on, s.ts,
       (s.online AND coalesce(board.online, false)) AS online
FROM device_states s
JOIN devices relay ON relay.guid = s.device_guid
JOIN relay_settings r ON r.relay_id = relay.id
JOIN device_links l ON l.target_device_id = relay.id
JOIN devices controller ON controller.id = l.source_device_id
LEFT JOIN device_states board ON board.device_guid = controller.guid;

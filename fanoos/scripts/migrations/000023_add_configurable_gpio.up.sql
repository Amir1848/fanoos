ALTER TABLE devices
    ADD COLUMN controller_button_pin SMALLINT NOT NULL DEFAULT 4;

ALTER TABLE device_links
    ADD COLUMN output_pin SMALLINT,
    ADD COLUMN button_pin SMALLINT;

-- Preserve the existing GPIO mapping on boards provisioned with the default plan.
WITH circuits AS (
    SELECT dl.id,
           row_number() OVER (PARTITION BY controller.id ORDER BY light.id, dl.id) AS slot
    FROM device_links dl
    JOIN devices controller
      ON controller.id IN (dl.source_device_id, dl.target_device_id)
     AND controller.device_type = 2
    JOIN devices light
      ON light.id IN (dl.source_device_id, dl.target_device_id)
     AND light.device_type = 1
    WHERE dl.link_type = 1
), default_pins(slot, output_pin, button_pin) AS (
    VALUES (1, 2, 5), (2, 25, 26), (3, 27, 14), (4, 13, 23),
           (5, 22, 21), (6, 19, 18), (7, 17, 16), (8, 33, 32)
)
UPDATE device_links dl
SET output_pin = p.output_pin, button_pin = p.button_pin
FROM circuits c JOIN default_pins p ON p.slot = c.slot
WHERE c.id = dl.id;

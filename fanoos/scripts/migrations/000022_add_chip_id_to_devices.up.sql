-- Device provisioning identity: the ESP32's WiFi STA MAC ("AA:BB:CC:DD:EE:FF",
-- uppercase-normalized by the application layer). Only controllers have
-- hardware; lights/sensors stay NULL. UNIQUE so two boards can't claim one
-- identity. Devices fetch their config from the backend by this chip_id
-- (see docs/architucture.md §7).
ALTER TABLE devices ADD COLUMN chip_id VARCHAR(17) UNIQUE NULL;

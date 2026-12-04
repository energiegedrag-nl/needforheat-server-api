# Rename device types from twomes- to nfh- (December 2026)

Firmware built on needforheat-generic-firmware with the rename (PR #87) names its device types `nfh-…` instead of `twomes-…`, for example
`nfh-co2-occupancy-scd41-m5coreink-firmware` and `nfh-p1-reader-firmware`. A device's name starts with the
CRC-16/XMODEM of its device type name, so devices with the new firmware also get new names.

This server version maps the hash of the old name of a renamed type (`twomes-…` for `nfh-…`) to the renamed type,
so devices that still run older firmware can be provisioned after the rename as well. Existing devices keep
working: they refer to their type by id and authenticate with their bearer token.

## Order

1. Deploy this server version (test, then production).
2. Rename the device types, in each database (test and production):

    ```sql
    SELECT id, name FROM device_type WHERE name LIKE 'twomes-%';
    UPDATE device_type SET name = CONCAT('nfh-', SUBSTRING(name, 8)) WHERE name LIKE 'twomes-%';
    ```

3. Restart the API, which reads the device type hashes at start.
4. Rename the device folders in needforheat-manuals (`devices/twomes-…` to `devices/nfh-…`) and the device names
   in the manual server's configuration, and deploy them: the app finds a device's manuals by its type name.
5. Release the firmware with the new names; flash and provision devices with it.

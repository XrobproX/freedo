# freedo RU02 test

This add-on runs the image built from the `experiment/ru02-dazzle` branch of
XrobproX/freedo. It is separate from the original freedo add-ons.
The experimental RU02 notification is off by default and has not been
confirmed on hardware.

Before switching, download a backup from the running freedo add-on. The backup
contains the network key; keep it private. Stop the original add-on and turn off
its start-on-boot option. Configure the test add-on with the same radio bridge
and leave Transmit off. Start it, restore the backup, check the installation,
and only then enable Transmit. Never run two coordinators on the same radio
network.

In the test dashboard, open Rooms and devices and expand the RU02. Enable
the experimental notification only for the chosen RU02, then change the room
setpoint manually and observe the display and normal heating behavior. The
switch shows the configuration freedo serves, not a confirmation from the
device. It is available only when the installation declares no boiler, the
thermostat's interface module is explicitly cleared, and it belongs to a room.
Do not change an interface module ID solely to enable this test. Setting an
interface ID resets the served notification value and requests a re-read.
Disabling the no-boiler setting also resets it while a safe refresh is possible;
if the thermostat has no room, its existing document is held instead. A re-read
request does not confirm the device applied the configuration.
The config re-read and firmware behavior may affect room control; stop the test
if anything behaves unexpectedly. Disable the switch before rolling back and
allow the device to re-read the configuration.

To return, stop the test add-on and start the original. The add-ons have separate
databases, so changes made during the test do not appear in the original unless
a compatible backup is restored. A backup from a newer database schema may be
refused by an older version. See the upstream
[switching and rollback instructions](https://github.com/CappyT/freedo/blob/main/addon-beta/DOCS.md).

The `Build RU02 test add-on` workflow builds the experiment branch and publishes
the image. Its version input must match `version` in `config.yaml`. Make the
GitHub Container Registry package public before installing the add-on. For each
new image, increment the numeric base version and update `config.yaml`; Home
Assistant may not recognize a change to the `ru02test` suffix alone as newer.
Do not overwrite a version that Home Assistant has already installed.

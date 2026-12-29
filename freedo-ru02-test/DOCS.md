# freedo RU02 test

This add-on runs the image built from the `feat/change-notification-switch` branch of
XrobproX/freedo. It is separate from the original freedo add-ons.
The change notification of an RU02 is off by default. The animation ran on one
RU02 without a boiler. It is not tested with a boiler connected.

Before switching, download a backup from the running freedo add-on. The backup
contains the network key; keep it private. Stop the original add-on and turn off
its start-on-boot option. Configure the test add-on with the same radio bridge
and leave Transmit off. Start it, restore the backup, check the installation,
and only then enable Transmit. Never run two coordinators on the same radio
network.

In the test dashboard, open Rooms and devices and expand the device. Turn on
Change notification, then change the room setpoint and watch the display and the
heating. On a valve each change of the switch costs one full motor stroke.

The switch of an RU02 shows what freedo serves, not a confirmation from the
device. It needs a known or cleared interface module ID and a room. Do not
change an interface module ID only for this test. To confirm that the RU02 took
the setting, look in the add-on log for its read of `d/<serial>/config` with
`coap-ack 2.05`. A later `2.03` shows that it still holds the document. Remove
the serial number before you share a log.

Stop the test if the heating behaves unexpectedly. Turn the switch off and let
the device read its configuration again before you go back.

To return, stop the test add-on and start the original. The add-ons have separate
databases, so changes made during the test do not appear in the original unless
a compatible backup is restored. A backup from a newer database schema may be
refused by an older version. See the upstream
[switching and rollback instructions](https://github.com/CappyT/freedo/blob/main/addon-beta/DOCS.md).

The `Build RU02 test add-on` workflow builds this branch and publishes
the image. Its version input must match `version` in `config.yaml`. Make the
GitHub Container Registry package public before installing the add-on. For each
new image, increment the numeric base version and update `config.yaml`; Home
Assistant may not recognize a change to the `ru02test` suffix alone as newer.
Do not overwrite a version that Home Assistant has already installed.

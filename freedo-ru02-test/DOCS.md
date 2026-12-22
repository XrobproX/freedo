# freedo RU02 test

This add-on runs the image built from the `experiment/ru02-dazzle` branch of
XrobproX/freedo. It is separate from the original freedo add-ons. The branch
does not yet implement RU02 Dazzle mode.

Before switching, download a backup from the running freedo add-on. The backup
contains the network key; keep it private. Stop the original add-on and turn off
its start-on-boot option. Configure the test add-on with the same radio bridge
and leave Transmit off. Start it, restore the backup, check the installation,
and only then enable Transmit. Never run two coordinators on the same radio
network.

To return, stop the test add-on and start the original. The add-ons have separate
databases, so changes made during the test do not appear in the original unless
a compatible backup is restored. A backup from a newer database schema may be
refused by an older version. See the upstream
[switching and rollback instructions](https://github.com/CappyT/freedo/blob/main/addon-beta/DOCS.md).

The `Build RU02 test add-on` workflow builds the experiment branch and publishes
the image. Its version input must match `version` in `config.yaml`. Make the
GitHub Container Registry package public before installing the add-on. For each
new image, use a new version and update `config.yaml`; do not overwrite a version
that Home Assistant has already installed.

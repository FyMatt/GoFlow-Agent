# Updates

The desktop app provides one-click updates under Settings → Updates. It contacts the configured GitHub Release source only after the user explicitly checks for or installs an update; it does not silently replace the program in the background.

The updater downloads the release archive for the current platform, verifies the SHA256 digest and any available release signature, extracts safely into a staging directory, preserves files created or modified by the user according to the install baseline manifest, checks the staged integrity, then replaces the program and restarts. A failed checksum, interrupted download or extraction error never overwrites the currently working installation.

For source checkouts or manual deployments, download the official release archive and extract it completely as described in the installation guide. Do not copy only `goflow.exe`, and do not overwrite files in a running installation by hand. Keep a backup of the previous version or data before updating; to roll back, restore the previous complete directory and restart.

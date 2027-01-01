# winget package

`scripts/update-winget.sh <version>` writes the three manifests in this folder after a release.
The *Windows installer* workflow checks them and installs, starts and removes the app on Windows.

To submit a version (needs a GitHub account and, once, Microsoft's Contributor License Agreement):

1. Fork `microsoft/winget-pkgs` and create a branch.
2. Copy the three `.yaml` files to `manifests/m/MailCove/MailCove/<version>/`.
3. Open a pull request titled `New package: MailCove.MailCove version <version>`
   (later versions: `Update: MailCove.MailCove to <version>`), with one version per pull request.
4. Follow the checks there. Microsoft scans the installer, which is not code-signed.

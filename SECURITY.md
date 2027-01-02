# Reporting a security issue

Please keep vulnerability details out of public issues, pull requests and screenshots.

1. Open the [repository security page](https://github.com/saiarlen/deployCP/security). If **Report a vulnerability** is available, use it to send a private report.
2. Otherwise, contact [@saiarlen](https://github.com/saiarlen) through a private contact channel listed on the profile. If no private contact is available, ask for a reporting channel in a public issue with **no vulnerability details**.
3. Include the affected release, host distribution, enabled components, expected behavior, observed impact and a minimal reproduction using synthetic data on a host you own.

Never include real passwords, setup tokens, recovery codes, private keys, cookies, customer information or raw database dumps. If a credential has been exposed, revoke or rotate it immediately. Coordinate disclosure with the maintainer before publishing technical details.

## Operating safely

Review the [security guide](https://saiarlen.github.io/deployCP/security.html), [process boundaries](docs/separated-panel.md) and [upgrade procedure](docs/upgrade-recovery.md). Use trusted releases and workloads, protect access to administrative accounts and test recovery on an isolated host. Check the [releases page](https://github.com/saiarlen/deployCP/releases) for updates.

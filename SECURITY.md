# Security

## Supported versions

Only the newest release gets security fixes. Before you report a problem, check
that it is also in the newest release or in the branch `main`.

## Report a vulnerability

Report it in private with GitHub: open the tab "Security" of the repository and
select "Report a vulnerability", or use
[this link](https://github.com/dusansimic/cmsy/security/advisories/new).

Do not open a public issue for it. If you do not see the button, open an issue
that only asks for a private way to report. Give no details in it.

Tell:

- the version (`docker compose exec cmsy cmsy version`),
- the steps to see the problem,
- what an attacker can do with it.

Do not send real content, passwords, tokens or keys.

One person maintains cmsy, so an answer can take some days. A fix comes as a new
release with a security advisory.

## Check a release

The image, the npm package and the files of a release have a signed statement
that says which workflow made them. To check them with the
[GitHub CLI](https://cli.github.com):

```sh
gh attestation verify oci://ghcr.io/dusansimic/cmsy:0.1.0 --repo dusansimic/cmsy
gh attestation verify cmsy-deploy-0.1.0.tar.gz --repo dusansimic/cmsy
```

The image for each CPU type also has a signed list of its Debian and Go packages
(SBOM, in the SPDX format). The licences of all Go and JavaScript packages are
in the file `/usr/share/doc/cmsy/THIRD_PARTY_LICENSES` of the image.

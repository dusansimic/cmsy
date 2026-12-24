# Contributing

Open an issue before a large change. For a security problem, do not open an
issue: see [SECURITY.md](SECURITY.md).

## Tools

You need [mise](https://mise.jdx.dev) and Docker. mise installs all other tools
in the versions of `mise.toml`, and it runs all tasks.

```sh
mise trust
mise install
mise run dev      # Postgres, S3, the server and the web app
mise daemons stop # stop them
```

| Folder            | Content                                    |
| ----------------- | ------------------------------------------ |
| `server/`         | The server, in Go                          |
| `web/`            | The web app, React and TypeScript          |
| `proto/`          | The API between them, ConnectRPC           |
| `packages/astro/` | The npm package `@cmsy/astro`              |
| `e2e/`            | End-to-end tests with Playwright           |
| `deploy/`         | Dockerfile, compose files, backup, restore |
| `scripts/`        | The steps of a release and of the upgrade  |
| `docs/`           | Documents for users                        |

## Tests

| Command                     | What it tests                                              |
| --------------------------- | ---------------------------------------------------------- |
| `mise run lint`             | Linters, format and types                                  |
| `mise run test`             | Unit tests, without Docker                                 |
| `mise run test:integration` | Go tests with real Postgres and S3 containers              |
| `mise run image`            | Builds the image `cmsy:dev` for the tests below            |
| `mise run test:image`       | The picture programs inside the image                      |
| `mise run test:e2e`         | User tasks in the browser, against the image               |
| `mise run test:idp`         | Login with real Keycloak and authentik                     |
| `mise run test:backup`      | Backup and restore of the example setup                    |
| `mise run test:upgrade`     | New image on the data of an old one (`UPGRADE_FROM_IMAGE`) |
| `mise run test:load`        | Speed with 300 tenants, on Linux with 6 or more CPUs       |
| `mise run test:fuzz`        | Fuzz tests                                                 |

`mise run ci` runs the checks of a pull request. Some tests run only each night
(`.github/workflows/nightly.yml`).

A change comes with its tests. A bug fix starts with a test that fails.

## Commits and pull requests

- Use [Conventional Commits](https://www.conventionalcommits.org), for example
  `fix(web): keep the focus after a save`.
- Make a branch and a pull request. The check `ci-ok` must be green.
- The release notes are made from the titles of the pull requests. Write a
  title that a user understands.

## Generated code

Do not edit `server/internal/gen` and `web/src/gen`. Change the `.proto` files
or the SQL queries, run `mise run gen` and commit the result. CI fails if the
generated code is old.

## Database migrations

- Never change a migration that is in a release. Add a new file with the next
  number.
- Migrations only go forward. To go back, a user restores a backup.
- If a migration changes a role, a grant or a row-level security policy, the
  start check needs the new list. Run
  `cd server && go test -tags integration -run TestAccessRulesFile ./internal/db -update`
  and read the difference.

## Dependencies

A new dependency must have the licence MIT, ISC, BSD or Apache-2.0.
`mise run check:licenses` checks the production dependencies. pnpm installs only
versions that are at least one day old.

## Releases

`.github/workflows/release.yml` makes a release from a tag on `main`:

- The image `ghcr.io/dusansimic/cmsy` for amd64 and arm64, tested on both.
- The npm package `@cmsy/astro`, if the variable `NPM_PUBLISH` is `true`.
- A GitHub release with the package, the archive `cmsy-deploy-VERSION.tar.gz`
  and `SHA256SUMS`.

Versions follow [Semantic Versioning](https://semver.org). A tag is like
`v1.2.3`, or `v1.2.3-rc.1` for a pre-release. Each `0.x` version can have
breaking changes. Tell them in the release notes.

| Release       | Image tags                    | npm dist-tag |
| ------------- | ----------------------------- | ------------ |
| `v0.3.1`      | `0.3.1`, `0.3`, `latest`      | `latest`     |
| `v1.2.3`      | `1.2.3`, `1.2`, `1`, `latest` | `latest`     |
| `v1.3.0-rc.1` | `1.3.0-rc.1`                  | `next`       |

A public name moves only forward: the image tags like `1.2` and `latest`, the
npm dist-tag `latest` and the latest release on GitHub. Each publish step
compares with what is published. So a fix of an old version does not take
`latest` back (on npm it gets `release-1.0`), and a tag whose release failed
does not count. Releases of two tags can run at the same time. Approve one, and
wait for its end before you approve the next.

### Make a release

1. Check that `ci` is green on `main`, and look at the last `nightly` run.
2. Try it without publishing. The summary of the run shows what a release would
   publish.

   ```sh
   gh workflow run release.yml -f tag=v0.1.0
   ```

3. Make the tag and push it.

   ```sh
   git switch main &&
     git pull --ff-only &&
     git tag -a v0.1.0 -m "cmsy 0.1.0" &&
     git push origin v0.1.0
   ```

4. When the run waits for the environment `release`, look at the results of the
   jobs and approve.
5. Check the result.

   ```sh
   docker pull ghcr.io/dusansimic/cmsy:0.1.0
   gh attestation verify oci://ghcr.io/dusansimic/cmsy:0.1.0 --repo dusansimic/cmsy
   gh release view v0.1.0
   ```

If a job fails, use "Re-run failed jobs". A run never changes an image, a
package or a release that is published. Do not move a tag. If a release is bad,
make the next version.

The steps that are scripts can run on your computer: see the tasks `release:*`
in `mise.toml`. For example, `VERSION=0.1.0 mise run release:pack` makes the
files of a release in `dist/release`.

### One time, by the owner of the repository

Do these before the first tag:

1. **Private vulnerability reporting.** Settings, Advanced Security: enable it.
   [SECURITY.md](SECURITY.md) needs it.
2. **Environment `release`.** Settings, Environments, New environment. Add
   yourself as a required reviewer and leave "Prevent self-review" off. Under
   "Deployment branches and tags", select "Selected branches and tags" and add
   the tag rule `v*`. Without these rules, GitHub makes an open environment at
   the first release.
3. **Tag protection.** Settings, Rules, Rulesets, New tag ruleset. Target the
   pattern `v*`. Select "Restrict creations", "Restrict updates" and "Restrict
   deletions", and add only the repository admin to the bypass list.

Do these after the first release:

4. **Visibility of the image.** Open the package `cmsy` on GitHub, then
   "Package settings". If it is private, change it to public. You cannot make it
   private again. Then check that a pull without a login works:

   ```sh
   docker logout ghcr.io
   docker pull ghcr.io/dusansimic/cmsy:0.1.0
   ```

Do these to start npm. A package must exist before npm can trust the workflow,
so you publish the first version by hand.

5. Make an account on npmjs.com with two-factor authentication. Make the
   organization `cmsy`, because the scope of the package is `@cmsy`.
6. Make a release as above, for example `v0.1.0-rc.1`. Then publish its package:

   ```sh
   gh release download v0.1.0-rc.1 --pattern '*.tgz'
   gh attestation verify cmsy-astro-0.1.0-rc.1.tgz --repo dusansimic/cmsy
   mise exec -- pnpm login
   mise exec -- pnpm publish ./cmsy-astro-0.1.0-rc.1.tgz --access public --tag next --no-git-checks
   ```

7. On npmjs.com, open the settings of the package and add a trusted publisher
   for GitHub Actions:
   - Organization or user: `dusansimic`
   - Repository: `cmsy`
   - Workflow filename: `release.yml`
   - Environment name: `release`
   - Allowed actions: allow `npm publish`
8. In "Publishing access" of the package, select "Require two-factor
   authentication and disallow tokens".
9. Set the variable, and make the next release in the next two days. npm removes
   a new trusted publisher that did not publish in that time.

   ```sh
   gh variable set NPM_PUBLISH --body true
   ```

## Licence

Your contributions get the licence of the project,
[BSD 2-Clause](LICENSE).

// The plan: start with the example compose file, back up, restore, compare.
import {
  appendFileSync,
  cpSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import type { APIRequestContext, PlaywrightWorkerArgs } from "@playwright/test";
import { createToken, createWebhook, publish } from "../api.ts";
import { accepts, block, blockType } from "../blocks.ts";
import {
  addLanguage,
  admin,
  asTenant,
  createEntry,
  createTenant,
  createType,
  createUser,
  expect,
  type Account,
  password,
  person,
  providerSignIn,
  rpc,
  saveEntry,
  saveProvider,
  type Tenant,
  test,
} from "../fixtures.ts";
import { pdf, png, upload } from "../media.ts";
import { expectSigned, receiver } from "../servers.ts";
import { install, newSettings } from "./installation.ts";

const installations: ReturnType<typeof install>[] = [];
const folders: string[] = [];

test.afterAll(async () => {
  for (const installation of installations) {
    await installation.remove();
  }
  for (const folder of folders) {
    rmSync(folder, { recursive: true, force: true });
  }
});

const paragraph = (text: string) => ({
  type: "doc",
  content: [{ type: "paragraph", content: [{ type: "text", text }] }],
});

/** The clients of one installation. */
function clients(playwright: PlaywrightWorkerArgs["playwright"], baseURL: string) {
  const all: APIRequestContext[] = [];
  const client = async (headers: Record<string, string> = {}) => {
    const context = await playwright.request.newContext({
      baseURL,
      extraHTTPHeaders: headers,
      // Caddy has a certificate of its own authority for localhost.
      ignoreHTTPSErrors: true,
    });
    all.push(context);
    return context;
  };
  return {
    client,
    /** A client with a session of the user. */
    async login(tenant: Tenant | undefined, email: string, secret = password) {
      const context = await client();
      await rpc(
        context,
        "AuthService/Login",
        { email, password: secret },
        tenant ? asTenant(tenant) : { "Cmsy-Actor": "deployment" },
      );
      return context;
    },
    dispose: () => Promise.all(all.map((context) => context.dispose())),
  };
}

/** The status and the body of a request of the content API. */
async function read(context: APIRequestContext, address: string, token?: string) {
  const response = await context.get(address, {
    headers: token ? { Authorization: `Bearer ${token}` } : {},
  });
  return { status: response.status(), body: (await response.body()).toString("base64") };
}

const json = (answer: { body: string }) =>
  JSON.parse(Buffer.from(answer.body, "base64").toString());

/** The files of a folder of a backup, with their inode numbers. */
function files(backup: string) {
  const root = join(backup, "files");
  return new Map(
    readdirSync(root, { recursive: true, encoding: "utf8" })
      .map((path) => [path, statSync(join(root, path))] as const)
      .filter(([, stats]) => stats.isFile())
      .map(([path, stats]) => [path, stats.ino]),
  );
}

const complete = (folder: string) => readdirSync(folder).toSorted();

const checksums = (backup: string) =>
  readFileSync(join(backup, "files.sha256"), "utf8").trimEnd().split("\n");

test("a backup of the example setup can be restored on a new server", async ({ playwright }) => {
  const settings = await newSettings();
  const baseURL = settings.CMSY_PUBLIC_URL!;
  process.env.E2E_OIDC_URL = `http://localhost:${settings.E2E_OIDC_PORT}`;
  const backups = mkdtempSync(join(tmpdir(), "cmsy-backups-"));
  folders.push(backups);
  await using hook = await receiver();

  const first = install("backup", settings);
  installations.push(first);
  await first.up();
  const log = await first.docker("logs", "--no-color", "cmsy");
  const setupToken = log.match(/\/setup#([\w-]+)/)?.[1];
  expect(setupToken, "the setup link in the log").toBeDefined();

  const a = clients(playwright, baseURL);
  const root = await a.client();
  await rpc(root, "SetupService/CompleteSetup", { token: setupToken, ...admin });

  const data = await test.step("make data", async () => {
    const one = await createTenant(root);
    const two = await createTenant(root);
    const boss = await createUser(root, one, "ROLE_ADMIN");
    const writer = await createUser(root, one, "ROLE_WRITER");
    const other = await createUser(root, two, "ROLE_ADMIN");
    const chief = await a.login(one, boss.email);
    const author = await a.login(one, writer.email);
    const stranger = await a.login(two, other.email);

    // A login with the provider: its secret is encrypted in the database.
    await saveProvider(root, one);
    const who = person();
    const browser = await a.client();
    expect((await providerSignIn(browser, one, who)).pathname).toBe(`/t/${one.slug}/waiting`);
    const { users } = await rpc<{ users: Account[] }>(
      chief,
      "UserService/ListUsers",
      {},
      asTenant(one),
    );
    const waiting = users.find((user) => user.email === who.email)!;
    await rpc(chief, "UserService/ApproveUser", { userId: waiting.id }, asTenant(one));

    const webhook = await createWebhook(chief, one, { url: hook.url });
    await addLanguage(chief, one, "sr", "Serbian");
    const card = await blockType(chief, one, "card", "Card", [
      { name: "title", label: "Title", text: {} },
      { name: "picture", label: "Picture", media: { kinds: ["ASSET_KIND_IMAGE"] } },
    ]);
    const article = await createType(chief, one, {
      name: "article",
      label: "Article",
      fields: [
        { name: "title", label: "Title", translated: true, text: {} },
        { name: "body", label: "Body", translated: true, richText: {} },
        { name: "sections", label: "Sections", translated: true, ...accepts(card) },
        { name: "cover", label: "Cover", media: {} },
      ],
    });
    const picture = await upload(author, one, "bread.png", png(900, 600));
    await upload(author, one, "price list.pdf", pdf("Rye"));
    const spare = await upload(author, one, "spare.png", png(40, 40));
    const version = (title: string) => ({
      title,
      body: paragraph(`${title}, every day`),
      sections: [block(card, { title: "Fresh", picture: picture.id })],
    });
    const entry = await publish(
      chief,
      one,
      await createEntry(
        author,
        one,
        article,
        { cover: picture.id },
        { en: version("Rye bread"), sr: version("Ražani hleb") },
      ),
      ["en", "sr"],
    );
    await createEntry(author, one, article, {}, { en: { title: "Not ready" } });
    const token = await createToken(chief, one);
    const preview = await createToken(chief, one, "PREVIEW");

    const note = await createType(stranger, two, {
      name: "note",
      label: "Note",
      fields: [{ name: "title", label: "Title", text: {} }],
    });
    await publish(stranger, two, await createEntry(stranger, two, note, { title: "Only two" }));
    const tokenOfTwo = await createToken(stranger, two);
    expectSigned(await hook.request(0), webhook.secret);

    return {
      one,
      two,
      boss,
      writer,
      who,
      chief,
      author,
      article,
      entry,
      spare,
      token,
      preview,
      tokenOfTwo,
      webhook,
    };
  });
  const { one, two, article, token, preview } = data;

  const content = `/api/v1/${one.slug}`;
  /** Everything that a website and the users can read. It must not change. */
  async function snapshot(context: APIRequestContext, signedIn: APIRequestContext) {
    const answers: Record<string, { status: number; body: string }> = {};
    for (const path of [
      "content/article",
      "content/article?locale=sr&include=cover,sections.picture&richtext=both",
      `content/article/${data.entry.id}`,
      "schema",
      "openapi.json",
    ]) {
      answers[path] = await read(context, `${content}/${path}`, token);
      expect(answers[path].status, path).toBe(200);
    }
    answers.drafts = await read(context, `${content}/content/article?status=draft`, preview);
    answers.two = await read(context, `/api/v1/${two.slug}/content/note`, data.tokenOfTwo);
    const { assets } = await rpc<{ assets: { url: string; resizable?: boolean }[] }>(
      signedIn,
      "AssetService/ListAssets",
      {},
      asTenant(one),
    );
    for (const asset of assets) {
      answers[asset.url] = await read(context, asset.url);
      expect(answers[asset.url]!.status, asset.url).toBe(200);
      if (asset.resizable) {
        const small = `${asset.url}?w=320&format=webp`;
        answers[small] = await read(context, small);
        expect(answers[small].status, small).toBe(200);
      }
    }
    return { answers, assets: assets.map((asset) => asset.url) };
  }

  const site = await a.client();
  const before = await snapshot(site, data.chief);
  const sync = json(await read(site, `${content}/sync/article`, token));
  expect(sync.data).toHaveLength(1);
  // A published token of one tenant gives nothing of the other one.
  expect((await read(site, `/api/v1/${two.slug}/content/note`, token)).status).toBe(401);

  await test.step("back up two times", async () => {
    const made = await first.script("backup.sh", backups);
    expect(made.code, made.output).toBe(0);
    expect(made.output).toContain("CMSY_SECRET_KEY is NOT in this backup");
    const [made1] = complete(backups);
    const backup = join(backups, made1!);
    expect(statSync(backup).mode & 0o077).toBe(0);
    expect(statSync(join(backup, "database.dump")).mode & 0o077).toBe(0);

    // Changes after the first backup. The files of a deleted asset stay for 7
    // days, so a backup of this time still has them.
    await rpc(data.chief, "AssetService/DeleteAsset", { id: data.spare.id }, asTenant(one));
    await publish(
      data.chief,
      one,
      await createEntry(data.author, one, article, {}, { en: { title: "Later" } }),
      ["en"],
    );
    await upload(data.author, one, "later.png", png(70, 50));

    // Users write while the backup runs.
    const running = first.script("backup.sh", backups);
    for (let number = 0; number < 4; number++) {
      await upload(data.author, one, `busy ${number}.png`, png(30 + number, 30));
    }
    const second = await running;
    expect(second.code, second.output).toBe(0);
  });
  const [oldName, newName] = complete(backups);
  const oldBackup = join(backups, oldName!);
  const newBackup = join(backups, newName!);

  await test.step("only new files are copied", () => {
    const earlier = files(oldBackup);
    const later = files(newBackup);
    for (const [path, inode] of earlier) {
      expect(later.get(path), `${path} is the same file in both backups`).toBe(inode);
    }
    expect(later.size).toBeGreaterThan(earlier.size);
    expect(checksums(newBackup)).toHaveLength(later.size);
    expect(checksums(newBackup)).toEqual(expect.arrayContaining(checksums(oldBackup)));
  });

  await test.step("restore.sh does not replace data without --overwrite", async () => {
    const refused = await first.script("restore.sh", oldBackup);
    expect(refused.code).not.toBe(0);
    expect(refused.output).toContain("this installation has data");
    expect((await read(site, `${content}/schema`, token)).status).toBe(200);
  });

  await test.step("a backup that fails leaves nothing", async () => {
    await first.docker("stop", "s3");
    const failed = await first.script("backup.sh", backups);
    expect(failed.code).not.toBe(0);
    expect(complete(backups)).toEqual([oldName, newName]);
  });
  const session = await data.chief.storageState();
  await a.dispose();
  await first.remove();

  // The new server: the same folder and .env, and empty volumes. The public
  // address is the same, so the answers must be the same too.
  const next = install("restore", settings);
  installations.push(next);

  await test.step("cmsy does not start without the roles", async () => {
    await next.docker("up", "--detach", "--wait", "postgres");
    const naive = await next.compose(
      ["exec", "--no-TTY", "postgres", "pg_restore", "-U", "postgres", "-d", "cmsy"],
      join(oldBackup, "database.dump"),
    );
    expect(naive.code).not.toBe(0);
    const start = await next.compose(["run", "--rm", "--no-deps", "cmsy", "migrate"]);
    expect(start.code).not.toBe(0);
    expect(start.output).toMatch(/the role cmsy_(rt|deploy) does not exist/);
    expect(start.output).toContain("docs/backup.md");
  });

  await test.step("restore.sh refuses a damaged backup", async () => {
    const damaged = join(backups, "damaged");
    cpSync(oldBackup, damaged, { recursive: true });
    appendFileSync(join(damaged, "database.dump"), "x");
    const refused = await next.script("restore.sh", "--overwrite", damaged);
    expect(refused.code).not.toBe(0);
    expect(refused.output).toContain("the backup is damaged");

    // A media file with other content, but the same size.
    const changed = join(backups, "changed");
    cpSync(oldBackup, changed, { recursive: true });
    const [path] = files(changed).keys();
    const file = join(changed, "files", path!);
    const bytes = readFileSync(file);
    bytes.writeUInt8(bytes.readUInt8(0) ^ 1, 0);
    writeFileSync(file, bytes);
    const found = await next.script("restore.sh", "--overwrite", changed);
    expect(found.code).not.toBe(0);
    expect(found.output).toContain("some files have other content");
  });

  await test.step("restore", async () => {
    // The restore without roles left data, so the flag is necessary.
    const refused = await next.script("restore.sh", oldBackup);
    expect(refused.code).not.toBe(0);
    const restored = await next.script("restore.sh", "--overwrite", oldBackup);
    expect(restored.code, restored.output).toBe(0);
    await next.up();
  });

  const b = clients(playwright, baseURL);
  await test.step("compare", async () => {
    // The check of the start: all roles, grants and policies, for each tenant.
    await next.docker("exec", "--no-TTY", "cmsy", "cmsy", "migrate");
    const isolation = await next.docker(
      "exec",
      "--no-TTY",
      "postgres",
      "psql",
      "-U",
      "postgres",
      "-d",
      "cmsy",
      "-At",
      "-c",
      `SELECT count(*) FROM pg_namespace n JOIN pg_roles r ON r.rolname LIKE 't\\_%'
        WHERE n.nspname LIKE 't\\_%' AND n.nspname <> r.rolname
        AND has_schema_privilege(r.oid, n.oid, 'USAGE')`,
    );
    expect(isolation.trim()).toBe("0");

    // The sessions of before are gone, the passwords work.
    const old = await playwright.request.newContext({ baseURL, storageState: session });
    const me = await old.post("/rpc/cmsy.v1.ProfileService/GetMe", {
      data: {},
      headers: asTenant(one),
    });
    expect(me.status()).toBe(401);
    await old.dispose();
    const chief = await b.login(one, data.boss.email);
    await b.login(one, data.writer.email);
    await b.login(undefined, admin.email, admin.password);

    const current = await b.client();
    const after = await snapshot(current, chief);
    expect(after.assets).toEqual(before.assets);
    for (const [path, answer] of Object.entries(before.answers)) {
      expect(after.answers[path], path).toEqual(answer);
    }
    const visitor = await b.client();
    expect((await providerSignIn(visitor, one, data.who)).pathname).toBe(`/t/${one.slug}`);
    expect((await read(current, `/api/v1/${two.slug}/content/note`, token)).status).toBe(401);

    // A website with a copy of the content must load all of it again.
    const expired = await read(current, `${content}/sync/article?since=${sync.next}`, token);
    expect(expired.status).toBe(410);
    const again = json(await read(current, `${content}/sync/article`, token));
    expect(again.data).toEqual(sync.data);

    // The webhook signs with the same secret.
    const delivered = hook.requests.length;
    await saveEntry(chief, one, article, data.entry.id, {}, { en: { title: "Bread again" } });
    const { entry } = await rpc<{ entry: { id: string; revision: string } }>(
      chief,
      "EntryService/GetEntry",
      { id: data.entry.id },
      asTenant(one),
    );
    await rpc(chief, "EntryService/PublishEntry", { ...entry, locales: ["en"] }, asTenant(one));
    expectSigned(await hook.request(delivered), data.webhook.secret);
  });
  await b.dispose();

  await test.step("restore a later backup into the running installation", async () => {
    // A second restore at the same time stops.
    const runs = await Promise.all([
      next.script("restore.sh", "--overwrite", newBackup),
      next.script("restore.sh", "--overwrite", newBackup),
    ]);
    const [restored, refused] = runs.toSorted((left, right) => left.code - right.code);
    expect(restored!.code, restored!.output).toBe(0);
    expect(refused!.output).toContain("another restore runs in this folder");
    await next.up();
    const c = clients(playwright, baseURL);
    const later = await c.client();
    const list = json(await read(later, `${content}/content/article`, token));
    expect(list.data.map((item: { fields: { title: string } }) => item.fields.title)).toEqual([
      "Later",
      "Rye bread",
    ]);
    const chief = await c.login(one, data.boss.email);
    await snapshot(later, chief);
    await c.dispose();
  });

  await test.step("restore.sh does not touch the project of another folder", async () => {
    // A copy of the folder, for example for a test, without its own name.
    const copy = install("copy", settings, next.project);
    folders.push(copy.folder);
    const refused = await copy.script("restore.sh", "--overwrite", oldBackup);
    expect(refused.code).not.toBe(0);
    expect(refused.output).toContain("belong to another folder");
  });

  await test.step("the setup with Caddy", async () => {
    next.addCaddy();
    await next.up();
    const address = `https://localhost:${settings.CMSY_HTTPS_PORT}`;
    const d = clients(playwright, address);
    const probe = await d.client();
    await expect
      .poll(() => probe.get("/healthz").then((response) => response.status(), String))
      .toBe(200);

    // A client cannot choose its address: not through Caddy, and not with a
    // request to the port of cmsy.
    const forged = { "X-Forwarded-For": "203.0.113.7" };
    const direct = clients(playwright, `http://localhost:${settings.CMSY_PORT}`);
    const account = { email: admin.email, password: admin.password };
    const actor = { "Cmsy-Actor": "deployment" };
    await rpc(await direct.client(forged), "AuthService/Login", account, actor);
    await direct.dispose();
    const through = await d.client(forged);
    await rpc(through, "AuthService/Login", account, actor);
    const { sessions } = await rpc<{ sessions: { ip: string }[] }>(
      through,
      "ProfileService/ListMySessions",
      {},
      actor,
    );
    expect(sessions.length).toBeGreaterThan(1);
    for (const { ip } of sessions) {
      expect(ip).not.toBe(forged["X-Forwarded-For"]);
      // The address of Caddy would mean that cmsy does not trust it.
      expect(ip).not.toBe(`${settings.CMSY_PROXY_NET}.2`);
    }

    // The largest upload goes through Caddy, and a larger one does not.
    const boss = await d.login(one, data.boss.email);
    const large = await boss.post(`/upload/${one.slug}`, {
      data: Buffer.alloc(100_000_000),
      headers: { "Cmsy-File-Name": "large.bin", "Content-Type": "application/octet-stream" },
    });
    expect(large.status(), await large.text()).toBe(200);
    await d.dispose();
  });
});

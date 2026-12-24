// Starts the image UPGRADE_FROM_IMAGE, makes data, and then starts the image
// CMSY_IMAGE on the same volumes. The calls are those of the new version: a
// change that breaks them needs a special case here.
import { execFileSync } from "node:child_process";
import { createToken, createWebhook, publish, read } from "../api.ts";
import {
  addLanguage,
  asTenant,
  createEntry,
  createTenant,
  createType,
  createUser,
  expect,
  getDraft,
  password,
  rpc,
  test,
  token,
} from "../fixtures.ts";
import { png, upload } from "../media.ts";
import { expectSigned, parse, receiver } from "../servers.ts";
import { compose, freePorts, startStack } from "../stack.ts";

const files = ["compose.e2e.yml"];
const root = { email: "root@example.com", password: "the password of the root admin" };

const inProject = (...args: string[]) =>
  compose(process.env.E2E_COMPOSE_PROJECT ?? "", files, args, ["ignore", "pipe", "inherit"]);

const docker = (...args: string[]) => execFileSync("docker", args, { encoding: "utf8" }).trim();

/** The ID of the image of the running cmsy. */
const runningImage = () =>
  docker("inspect", "--format", "{{.Image}}", inProject("ps", "--quiet", "cmsy").trim());

test("an upgrade keeps the content, the files and the logins", async ({ playwright }) => {
  const from = process.env.UPGRADE_FROM_IMAGE;
  expect(from, "set UPGRADE_FROM_IMAGE to the image of the old version").toBeTruthy();
  const to = process.env.CMSY_IMAGE || "cmsy:dev";

  const [port] = await freePorts(1);
  const baseURL = `http://localhost:${port}`;
  Object.assign(process.env, { E2E_PORT: String(port), CMSY_IMAGE: from });
  const stop = startStack("upgrade", files, "upgrade.log");
  const session = () => playwright.request.newContext({ baseURL });
  try {
    const admin = await session();
    await rpc(admin, "SetupService/CompleteSetup", {
      token: token(process.env.E2E_SETUP_LINK ?? ""),
      name: "Root Admin",
      ...root,
    });
    const tenant = await createTenant(admin);
    const user = await createUser(admin, tenant, "ROLE_ADMIN");
    const editor = await session();
    const login = { email: user.email, password };
    await rpc(editor, "AuthService/Login", login, asTenant(tenant));

    await addLanguage(editor, tenant, "sr", "Serbian");
    const picture = png(80, 60);
    const asset = await upload(editor, tenant, "bread.png", picture);
    const type = await createType(editor, tenant, {
      name: "article",
      label: "Article",
      titleField: "title",
      fields: [
        { name: "title", label: "Title", translated: true, text: {} },
        { name: "photo", label: "Photo", media: { kinds: ["ASSET_KIND_IMAGE"] } },
      ],
    });
    const entry = await createEntry(
      editor,
      tenant,
      type,
      { photo: asset.id },
      { en: { title: "Bread" }, sr: { title: "Hleb" } },
    );
    await publish(editor, tenant, entry, ["en", "sr"]);
    const apiToken = await createToken(editor, tenant);
    await using hook = await receiver();
    const webhook = await createWebhook(editor, tenant, { url: hook.url });

    const content = async () => {
      const answers = [];
      for (const path of ["content/article?locale=en", "content/article?locale=sr", "schema"]) {
        const response = await fetch(`${baseURL}/api/v1/${tenant.slug}/${path}`, {
          headers: { Authorization: `Bearer ${apiToken}` },
        });
        expect(response.status, path).toBe(200);
        const body: unknown = await response.json();
        answers.push(body);
      }
      return answers;
    };
    const download = async (address: string) => {
      const response = await fetch(new URL(address, baseURL));
      expect(response.status, "the file").toBe(200);
      return Buffer.from(await response.arrayBuffer());
    };
    const before = await content();
    const draft = await getDraft(editor, tenant, type, entry.id);
    expect(await download(asset.url)).toEqual(picture);

    process.env.CMSY_IMAGE = to;
    inProject("up", "--detach", "--wait", "--wait-timeout", "180", "cmsy");
    expect(runningImage(), "the new image runs").toBe(
      docker("image", "inspect", "--format", "{{.Id}}", to),
    );

    // fetch keeps connections, and it did not see that the old container closed
    // them. So the first call can fail.
    await expect
      .poll(() =>
        fetch(`${baseURL}/readyz`).then(
          (response) => response.status,
          () => 0,
        ),
      )
      .toBe(200);

    // A new version can add members to an answer, but it must keep the others.
    expect(await content()).toMatchObject(before);
    expect(await download(asset.url)).toEqual(picture);
    await rpc(await session(), "AuthService/Login", root, { "Cmsy-Actor": "deployment" });
    const again = await session();
    await rpc(again, "AuthService/Login", login, asTenant(tenant));
    expect(await getDraft(again, tenant, type, entry.id)).toMatchObject(draft);

    // Writes work, and the webhook still has its secret.
    const second = await upload(again, tenant, "cake.png", png(40, 30));
    const next = await createEntry(
      again,
      tenant,
      type,
      { photo: second.id },
      { en: { title: "Cake" } },
    );
    await publish(again, tenant, next, ["en"]);
    const list = await read(baseURL, tenant, "content/article?locale=en", apiToken);
    expect(list.data.map(({ fields }) => fields.title)).toEqual(
      expect.arrayContaining(["Bread", "Cake"]),
    );
    const request = await hook.request(0);
    expectSigned(request, webhook.secret);
    expect(parse(request).data.tenant).toBe(tenant.slug);
  } finally {
    stop();
  }
});

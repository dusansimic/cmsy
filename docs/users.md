# For the people who work with the content

## Get an account

Your administrator sends you an invite link. cmsy sends no email. Open the link
and select your name and a password. The link works one time, for 7 days. If
your site has a login provider, you can also use its button on the sign-in page.
Then an administrator must approve you.

If you forget your password, ask your administrator for a reset link.

## Roles

| You can                                                   | Writer | Editor | Administrator |
| --------------------------------------------------------- | :----: | :----: | :-----------: |
| Make and change drafts                                    |  yes   |  yes   |      yes      |
| Upload files                                              |  yes   |  yes   |      yes      |
| Delete entries that were never published                  |  yes   |  yes   |      yes      |
| Publish, unpublish and send back                          |        |  yes   |      yes      |
| Change content types, block types and languages           |        |  yes   |      yes      |
| Manage users, API tokens and webhooks, read the audit log |        |        |      yes      |
| Delete types, languages and data permanently              |        |        |      yes      |

## When an administrator leaves

A disabled account cannot sign in, but the person can have copies of secrets.
As another administrator:

1. Open **Users** and disable the account.
2. Look in the **Audit log** for accounts that the person made or changed.
3. Open **API tokens**. Delete each token that the person could copy, and make
   new ones for your websites.
4. Open **Webhooks**. For each webhook, select **New secret** and put the new
   secret into the website.

## Drafts and review

- Open **Content**, select a type and then **New entry**.
- cmsy saves your draft automatically. The website does not show a draft.
- Fields with `*` must have a value before publishing.
- If another person saves the same entry, cmsy puts their changes into your
  form. Check the form.
- A writer who has finished selects **Mark as ready**. Editors see the entry on
  the page **Review**.
- When you change a draft that is ready, the mark goes away. Mark it again.
- An editor can select **Send back** and write a note (at most 1,000
  characters). The writer finds the entry on the page **Sent back**.

## Publishing

An editor or administrator selects **Publish** and the languages to publish.
The website gets the published version. Later changes are a draft again until
the next publishing. **Unpublish** removes the entry from the website.

Fields that are the same in all languages change on the website for all
languages.

A link to an entry that is not published does not show on the website. Publish
that entry too.

## Languages

The content types say which fields have a translation. In an entry, select a
language, then **Add empty translation**, or copy from another language. You
publish each language separately.

## Preview

If the site has a preview address, **Preview** opens the draft on the website in
a new tab. Ask your developer if the button is missing.

## Files

- Upload on the page **Media**, or directly into a field of an entry.
- Write an **alternative text** for each picture. It says what the picture shows,
  for people who cannot see it.
- **Replace file** puts a new file in the place of an old one. The new file gets
  a new address. The website shows it after its next build or load.
- You cannot delete a file that an entry uses.
- A writer can change only own uploads that no entry uses.

**Everyone who has the address of a file can open it**, also if only a draft
uses it.

**Original photos keep their metadata**, for example the place where the photo
was taken. Remove it before the upload if other people must not see it.

// phei's channels: which are internal (our own servers) and which are external
// clouds, and how to add each one. The snippets follow phei's docs/<driver>.md
// (commit ae3fdf5) in the format of phei/channels.yaml; placeholders only.

const DOCS = "https://gitlab.autonubil.net/czeumer/phei/-/blob/main/docs";

// phei reads its config only at start, and compose does not notice a changed
// config file: recreate it.
export const APPLY = "./scripts/phei-config.py && docker compose up -d --force-recreate phei";

export const DRIVERS = [
  {
    name: "matrix", label: "Matrix", external: false,
    snippet: `drivers:
  matrix:
    homeserver: https://matrix.example.org
    user_id: "@phei:example.org"
    access_token_env: PHEI_MATRIX_TOKEN    # or password_env: PHEI_MATRIX_PASSWORD
addresses:
  matrix: "@you:example.org"
routes:
  - driver: inbox
  - driver: matrix`,
    secrets: [{ env: "PHEI_MATRIX_TOKEN", what: "the bot's access token (or PHEI_MATRIX_PASSWORD)" },
      { env: "PHEI_MATRIX_PICKLE_KEY", what: "only with end-to-end encryption: the key for its store" }],
  },
  {
    name: "rocketchat", label: "Rocket.Chat", external: false,
    snippet: `drivers:
  rocketchat:
    server_url: https://chat.example.com
    user_id: <the bot's user id>
    token_env: PHEI_ROCKETCHAT_TOKEN
addresses:
  rocketchat: you                          # your Rocket.Chat username
routes:
  - driver: inbox
  - driver: rocketchat`,
    secrets: [{ env: "PHEI_ROCKETCHAT_TOKEN", what: "the bot's personal access token" }],
  },
  {
    name: "mail", label: "Mail", external: false,
    snippet: `drivers:
  mail:
    from: "phei <phei@example.com>"
    secret_env: PHEI_MAIL_SECRET
    smtp:
      host: smtp.example.com
      username: phei@example.com
      password_env: PHEI_MAIL_PASSWORD
    imap:                                  # leave out to answer by link only
      host: imap.example.com
      username: phei@example.com
      password_env: PHEI_MAIL_PASSWORD
addresses:
  mail: you@example.com
routes:
  - driver: inbox
  - driver: mail
    events: [ask, end]`,
    secrets: [{ env: "PHEI_MAIL_SECRET", what: "any long random string (signs reply tags)" },
      { env: "PHEI_MAIL_PASSWORD", what: "the mailbox password" }],
  },
  {
    // One plugin, two channels: routes and running channels say teams / outlook.
    name: "microsoft", label: "Teams and Outlook", external: true, channels: ["teams", "outlook"],
    snippet: `drivers:
  microsoft:
    tenant_id: <directory (tenant) id>
    app_id: <application (client) id>
    app_secret_env: PHEI_MS_SECRET
    outlook:                               # leave out to use Teams only
      sender: phei@example.com
      originator_id: <provider id>
addresses:
  teams: <your Entra object id>
  outlook: you@example.com
routes:
  - driver: inbox
  - driver: teams                          # or outlook
    events: [ask]
    after: 15m`,
    secrets: [{ env: "PHEI_MS_SECRET", what: "the app registration's client secret" }],
    note: "Needs public_url reachable by Microsoft; phei's doc walks through the app registration.",
  },
  {
    name: "slack", label: "Slack", external: true,
    snippet: `drivers:
  slack:
    bot_token_env: PHEI_SLACK_BOT_TOKEN
    app_token_env: PHEI_SLACK_APP_TOKEN
addresses:
  slack: U012ABCDEF                        # your member id
routes:
  - driver: inbox
  - driver: slack`,
    secrets: [{ env: "PHEI_SLACK_BOT_TOKEN", what: "xoxb-… bot token" }, { env: "PHEI_SLACK_APP_TOKEN", what: "xapp-… app token (Socket Mode)" }],
  },
  {
    name: "signal", label: "Signal", external: true,
    snippet: `drivers:
  signal:
    url: http://signal-cli:8080            # a signal-cli REST API
    account: "+4915100000000"              # phei's number
addresses:
  signal: "+4915111111111"                 # your number
routes:
  - driver: inbox
  - driver: signal`,
    secrets: [],
    note: "Needs a signal-cli REST API service registered with phei's number.",
  },
  {
    name: "whatsapp", label: "WhatsApp", external: true,
    snippet: `drivers:
  whatsapp:
    phone_number_id: "123456789012345"
    access_token_env: PHEI_WHATSAPP_TOKEN
    app_secret_env: PHEI_WHATSAPP_APP_SECRET
    verify_token_env: PHEI_WHATSAPP_VERIFY_TOKEN
    template:
      name: phei_notification
addresses:
  whatsapp: "+49 151 11111111"
routes:
  - driver: inbox
  - driver: whatsapp`,
    secrets: [{ env: "PHEI_WHATSAPP_TOKEN", what: "the Cloud API access token" },
      { env: "PHEI_WHATSAPP_APP_SECRET", what: "the app secret" }, { env: "PHEI_WHATSAPP_VERIFY_TOKEN", what: "any string, also set in Meta's webhook" }],
    note: "Needs public_url reachable by Meta for the webhook.",
  },
].map((d) => ({ ...d, doc: `${DOCS}/${d.name}.md` }));

const BUILTIN = { inbox: false, log: false };

// isExternal: true for an external cloud, false for an internal channel, null
// for a channel this page does not know (a newer plugin).
export function isExternal(name) {
  if (name in BUILTIN) return BUILTIN[name];
  const d = DRIVERS.find((x) => x.name === name || x.channels?.includes(name));
  return d ? d.external : null;
}

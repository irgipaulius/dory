const fs = require("fs");
const path = require("path");

const api = process.env.COGS_PUBLIC_API_URL || "https://dory-api.example.com";
const page = process.env.COGS_PUBLIC_PAGE_ORIGIN || "https://dory.example.com";
const body = "window.DORY_CONFIG=" + JSON.stringify({ api: api, page: page }) + ";\n";
const out = path.join("public", "config.js");
fs.mkdirSync(path.dirname(out), { recursive: true });
fs.writeFileSync(out, body);

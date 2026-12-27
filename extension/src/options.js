// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only
//
// The page of the settings: the address, and what is missing if the switch
// does not work.
"use strict";

const byId = (id) => document.getElementById(id);
const text = (name) => browser.i18n.getMessage(name);

// readAddress takes "127.0.0.1:1080" or only the port, "" for anything else.
// Only this computer: everything the browser sends goes there.
function readAddress(typed) {
  const m = /^\s*(?:(?:127\.0\.0\.1|localhost):)?(\d{1,5})\s*$/.exec(typed);
  const port = m ? Number(m[1]) : 0;
  return port >= 1 && port <= 65535 ? `127.0.0.1:${port}` : "";
}

async function look() {
  byId("private").hidden = await browser.extension.isAllowedIncognitoAccess();
  const { levelOfControl } = await browser.proxy.settings.get({});
  byId("other").hidden = levelOfControl !== "controlled_by_other_extensions" && levelOfControl !== "not_controllable";
}

async function start() {
  document.documentElement.lang = browser.i18n.getUILanguage();
  for (const node of document.querySelectorAll("[data-text]")) node.textContent = text(node.dataset.text);
  byId("address").value = (await browser.storage.local.get({ address: "127.0.0.1:1080" })).address;
  byId("address").oninput = () => { byId("said").textContent = ""; };
  byId("form").onsubmit = async (e) => {
    e.preventDefault();
    const address = readAddress(byId("address").value);
    if (address) {
      await browser.storage.local.set({ address });
      byId("address").value = address;
    }
    byId("said").textContent = text(address ? "saved" : "wrong");
  };
  window.addEventListener("focus", look);
  await look();
}

if (typeof module === "undefined") start();
else module.exports = { readAddress };

// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only
//
// A click on the icon sends Firefox through TunnelSwitch, the next one takes
// that back. Nothing else: no access to pages, no connection of its own.
// Firefox keeps the setting over a restart and drops it with the extension.
"use strict";

const STANDARD = "127.0.0.1:1080";

// address is what the user typed on the page of the settings.
async function address() {
  return (await browser.storage.local.get({ address: STANDARD })).address;
}

async function isOn() {
  const { value, levelOfControl } = await browser.proxy.settings.get({});
  return levelOfControl === "controlled_by_this_extension" && value.proxyType === "manual";
}

async function turnOn() {
  await browser.proxy.settings.set({ value: {
    proxyType: "manual",
    http: "", ssl: "",
    socks: await address(),
    socksVersion: 5,
    proxyDNS: true, // or the names of the sites would be asked for at home
    passthrough: "",
  } });
  // Another extension may have the last word about the proxy.
  if (!(await isOn())) throw new Error("not in control");
}

async function show() {
  const on = await isOn();
  const kind = on ? "on" : "off";
  await browser.action.setIcon({ path: { 16: `icons/${kind}-16.png`, 32: `icons/${kind}-32.png` } });
  await browser.action.setTitle({ title: browser.i18n.getMessage(kind) });
  return on;
}

async function toggle() {
  try {
    if (await isOn()) await browser.proxy.settings.clear({});
    else await turnOn();
  } catch (err) {
    console.error(err);
    await browser.runtime.openOptionsPage(); // it says what is missing
  }
  return show();
}

browser.action.onClicked.addListener(toggle);
browser.proxy.settings.onChange.addListener(show);
browser.runtime.onStartup.addListener(show); // wakes this page when Firefox starts
browser.runtime.onInstalled.addListener(async ({ reason }) => {
  if (reason === "install") await browser.runtime.openOptionsPage();
});

// A new address counts at once.
browser.storage.onChanged.addListener(async (changes) => {
  if (changes.address && await isOn()) await turnOn();
});

show();

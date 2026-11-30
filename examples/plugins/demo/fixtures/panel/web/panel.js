// The panel uses the host bridge and writes each response into the page.
"use strict";

function show(id, text, tone) {
  const out = document.getElementById(id);
  out.textContent = `${new Date().toLocaleTimeString()}  ${text}`;
  out.className = "out" + (tone ? ` ${tone}` : "");
}

function bridge() {
  if (!window.agentCommander) throw new Error("window.agentCommander is missing: this page is not inside Agent Commander's panel host.");
  return window.agentCommander;
}

async function sayReady() {
  try {
    const context = await bridge().ready();
    show("bridge-out", "ready() answered:\n" + JSON.stringify(context, null, 2), "ok");
  } catch (error) {
    show("bridge-out", "ready() was refused: " + (error && error.message ? error.message : error), "refused");
  }
}

async function ping() {
  try {
    const answer = await bridge().command("qa.panel.ping", { note: "pressed in the panel" });
    show("bridge-out", "qa.panel.ping answered:\n" + JSON.stringify(answer, null, 2), "ok");
  } catch (error) {
    show("bridge-out", "qa.panel.ping was refused: " + (error && error.message ? error.message : error), "refused");
  }
}

async function unknownCommand() {
  try {
    const answer = await bridge().command("qa.panel.not_declared", {});
    show("bridge-out", "UNEXPECTED: an undeclared command was answered:\n" + JSON.stringify(answer), "ok");
  } catch (error) {
    show("bridge-out", "Expected refusal of qa.panel.not_declared: " + (error && error.message ? error.message : error), "refused");
  }
}

function readTheme() {
  const style = getComputedStyle(document.documentElement);
  const names = ["--ac-color-window", "--ac-color-foreground", "--ac-color-focus", "--ac-color-working",
    "--ac-radius-tile", "--ac-type-body-size", "--color-background-primary"];
  const lines = names.map((name) => `${name}: ${style.getPropertyValue(name).trim() || "(not set)"}`);
  lines.unshift(`data-theme: ${document.documentElement.getAttribute("data-theme") || "(not set)"}`);
  show("theme-out", lines.join("\n"));
}

document.addEventListener("DOMContentLoaded", () => {
  document.getElementById("ready").addEventListener("click", sayReady);
  document.getElementById("ping").addEventListener("click", ping);
  document.getElementById("unknown").addEventListener("click", unknownCommand);
  readTheme();
});
document.addEventListener("agentcommander:theme", readTheme);

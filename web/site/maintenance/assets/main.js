// SPDX-License-Identifier: GPL-3.0-only

// Resolve images beside this module on every localized page.
const frameSources = [1, 2, 3, 4].map((frame) => new URL(`frame-${frame}.png`, import.meta.url).href);
const backgroundFrames = document.querySelectorAll(".background__fill, .background__frame");
const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

const defaultConfig = {
  timerType: "countup",
  targetDate: "2023-07-07T00:00:00Z",
  frameDurationMs: 60,
  community: { url: "" },
  promos: { visible: false, items: [{ url: "#" }, { url: "#" }] },
};

let config = defaultConfig;
let animationId;
let timerId;
let currentFrame = 0;
let lastFrameTime = 0;

const resolvePublicUrl = (value) => {
  try {
    const url = new URL(String(value || "").trim());
    return url.protocol === "https:" || url.protocol === "http:" ? url.toString() : "";
  } catch {
    return "";
  }
};

const loadConfig = async () => {
  try {
    const response = await fetch(new URL("../config.json", import.meta.url), { cache: "no-cache" });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    const fileConfig = await response.json();
    return {
      ...defaultConfig,
      ...fileConfig,
      community: { ...defaultConfig.community, ...fileConfig.community },
      promos: { ...defaultConfig.promos, ...fileConfig.promos },
    };
  } catch (error) {
    console.warn("Could not load the configuration resource; using built-in defaults.", error);
    return defaultConfig;
  }
};

// All labels, explanatory text and links are already localized in each HTML
// document. This module only updates live values, visibility and configured URLs.
const applyConfig = () => {
  const isCountup = String(config.timerType).toLowerCase() === "countup";
  document.querySelector("#countup-label").hidden = !isCountup;
  document.querySelector("#countdown-label").hidden = isCountup;
  const community = document.querySelector("#community-link");
  const communityUrl = resolvePublicUrl(config.community.url);
  community.hidden = communityUrl === "";
  if (communityUrl) community.href = communityUrl;
  document.querySelector("#promos").hidden = config.promos.visible === false;
  const items = Array.isArray(config.promos.items) ? config.promos.items : [];
  ["#promo-one", "#promo-two"].forEach((selector, index) => {
    const link = document.querySelector(selector);
    const url = items[index] ? resolvePublicUrl(items[index].url) : "";
    link.hidden = !url;
    if (url) link.href = url;
  });
};

const pad = (value) => String(value).padStart(2, "0");
const updateTimer = () => {
  const target = Date.parse(config.targetDate);
  const invalid = document.querySelector("#timer-invalid");
  const expired = document.querySelector("#timer-expired");
  if (!Number.isFinite(target)) {
    clearInterval(timerId);
    invalid.hidden = false;
    document.querySelector("#countdown").hidden = true;
    return;
  }
  invalid.hidden = true;
  document.querySelector("#countdown").hidden = false;
  const timerType = String(config.timerType).toLowerCase() === "countup" ? "countup" : "countdown";
  const difference = timerType === "countup" ? Date.now() - target : target - Date.now();
  const totalSeconds = Math.floor(Math.max(0, difference) / 1000);
  const days = Math.floor(totalSeconds / 86400);
  const hours = Math.floor((totalSeconds % 86400) / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  document.querySelector("#days").textContent = days;
  document.querySelector("#day-one").hidden = days !== 1;
  document.querySelector("#day-other").hidden = days === 1;
  document.querySelector("#clock").textContent = `${pad(hours)}:${pad(minutes)}:${pad(seconds)}`;
  if (timerType === "countdown" && difference <= 0) {
    clearInterval(timerId);
    expired.hidden = false;
  } else {
    expired.hidden = true;
  }
};

const preloadFrames = () => Promise.all(frameSources.map((source) => new Promise((resolve) => {
  const image = new Image();
  image.onload = resolve;
  image.onerror = resolve;
  image.src = source;
})));

const showFrame = (index) => {
  backgroundFrames.forEach((frame) => { frame.src = frameSources[index]; });
};

const drawFrame = (time) => {
  const duration = Math.max(50, Number(config.frameDurationMs) || 140);
  if (time - lastFrameTime >= duration) {
    currentFrame = (currentFrame + 1) % frameSources.length;
    showFrame(currentFrame);
    lastFrameTime = time;
  }
  animationId = requestAnimationFrame(drawFrame);
};

const updateMotion = async () => {
  cancelAnimationFrame(animationId);
  if (reduceMotion.matches) {
    currentFrame = 0;
    showFrame(currentFrame);
    return;
  }
  await preloadFrames();
  lastFrameTime = performance.now();
  animationId = requestAnimationFrame(drawFrame);
};

const start = async () => {
  showFrame(0);
  config = await loadConfig();
  applyConfig();
  timerId = setInterval(updateTimer, 1000);
  updateTimer();
  updateMotion();
};

reduceMotion.addEventListener("change", updateMotion);
start();
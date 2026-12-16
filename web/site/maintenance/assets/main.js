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

// Keep each decoded frame attached to a stable image element. Reassigning src
// every animation tick can trigger revalidation once the browser evicts its
// temporary preload cache, and the next tick then aborts that in-flight load.
let frameGroups;
let frameLoadPromise;
let availableFrames = [];
let motionGeneration = 0;

const imageLoaded = (image) => new Promise((resolve) => {
  if (image.complete) {
    resolve(image.naturalWidth > 0);
    return;
  }
  const finish = (loaded) => {
    image.removeEventListener("load", success);
    image.removeEventListener("error", failure);
    resolve(loaded);
  };
  const success = () => finish(true);
  const failure = () => finish(false);
  image.addEventListener("load", success);
  image.addEventListener("error", failure);
});

const prepareFrames = () => {
  if (frameLoadPromise) return frameLoadPromise;
  frameGroups = [...backgroundFrames].map((first) => frameSources.map((source, index) => {
    const image = index === 0 ? first : document.createElement("img");
    image.className = first.className;
    image.alt = "";
    image.dataset.frame = String(index);
    image.dataset.active = String(index === 0);
    image.style.opacity = index === 0 ? "1" : "0";
    if (index !== 0) {
      image.src = source; // Assigned once; animation never changes image URLs.
      first.parentElement.appendChild(image);
    }
    return image;
  }));
  frameLoadPromise = Promise.all(frameGroups.map((group) => Promise.all(group.map(imageLoaded))))
    .then((loaded) => {
      availableFrames = frameSources.map((_, index) => index)
        .filter((index) => loaded.every((group) => group[index]));
      // Skip a frame that failed its initial load instead of retrying it each tick.
      return availableFrames;
    });
  return frameLoadPromise;
};

const showFrame = (index) => {
  frameGroups.forEach((group) => group.forEach((image, frame) => {
    const active = frame === index;
    if (image.dataset.active !== String(active)) {
      image.dataset.active = String(active);
      image.style.opacity = active ? "1" : "0";
    }
  }));
};

const drawFrame = (time) => {
  const duration = Math.max(50, Number(config.frameDurationMs) || 140);
  if (time - lastFrameTime >= duration) {
    const next = (availableFrames.indexOf(currentFrame) + 1) % availableFrames.length;
    currentFrame = availableFrames[next];
    showFrame(currentFrame);
    lastFrameTime = time;
  }
  animationId = requestAnimationFrame(drawFrame);
};

const updateMotion = async () => {
  const generation = ++motionGeneration;
  cancelAnimationFrame(animationId);
  const frames = await prepareFrames();
  if (generation !== motionGeneration) return;
  currentFrame = frames[0];
  showFrame(currentFrame);
  if (frames.length < 2 || reduceMotion.matches) return;
  lastFrameTime = performance.now();
  animationId = requestAnimationFrame(drawFrame);
};

const start = async () => {
  config = await loadConfig();
  applyConfig();
  timerId = setInterval(updateTimer, 1000);
  updateTimer();
  updateMotion();
};

reduceMotion.addEventListener("change", updateMotion);
start();
// tldx 1.7.0, run on 21 December 2026. Times are milliseconds from the start.
export const fields = {
  prefixes: "get",
  keywords: "teapot",
  suffixes: "hq",
  tlds: "com, dev, io",
};

export const summary =
  "Checked with tldx on 21 December 2026 in 0.5 seconds: 7 available, 5 taken.";

export const results: Record<string, { available: boolean; ms: number }> = {
  "teapot.com": { available: false, ms: 163 },
  "teapot.dev": { available: false, ms: 206 },
  "teapot.io": { available: false, ms: 277 },
  "getteapot.com": { available: false, ms: 156 },
  "getteapot.dev": { available: true, ms: 317 },
  "getteapot.io": { available: true, ms: 366 },
  "getteapothq.com": { available: true, ms: 538 },
  "getteapothq.dev": { available: true, ms: 298 },
  "getteapothq.io": { available: true, ms: 365 },
  "teapothq.com": { available: false, ms: 156 },
  "teapothq.dev": { available: true, ms: 311 },
  "teapothq.io": { available: true, ms: 521 },
};

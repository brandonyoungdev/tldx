import assert from "node:assert/strict";
import { test } from "node:test";
import { command, names, parse } from "./names.ts";
import { fields, results } from "./recorded.ts";

const domains = (input: typeof fields) =>
  names(parse(input)).map((name) => `${name.base}.${name.tld}`);

test("builds the names tldx --dry-run prints, in order", () => {
  assert.deepEqual(
    domains({ prefixes: "get,use", keywords: "lumen", suffixes: "hq", tlds: "com,io" }),
    [
      "lumen.com",
      "lumen.io",
      "getlumen.com",
      "getlumen.io",
      "getlumenhq.com",
      "getlumenhq.io",
      "uselumen.com",
      "uselumen.io",
      "uselumenhq.com",
      "uselumenhq.io",
      "lumenhq.com",
      "lumenhq.io",
    ],
  );
});

test("every default name has a recorded result", () => {
  assert.deepEqual(domains(fields).sort(), Object.keys(results).sort());
});

test("falls back to .com and leaves empty flags out of the command", () => {
  const input = { prefixes: "", keywords: "Lumen", suffixes: "", tlds: "" };
  assert.deepEqual(domains(input), ["lumen.com"]);
  assert.equal(command(parse(input)), "tldx lumen");
});

test("drops input a shell or registry would not accept", () => {
  const search = parse({
    prefixes: "get; rm",
    keywords: "-bad good $(x)",
    suffixes: "`hq`",
    tlds: ".io, .co.uk",
  });
  assert.deepEqual(search, {
    prefixes: ["rm"],
    keywords: ["good"],
    suffixes: [],
    tlds: ["io", "co.uk"],
  });
});

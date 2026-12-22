export interface Search {
  prefixes: string[];
  keywords: string[];
  suffixes: string[];
  tlds: string[];
}

export interface Name {
  base: string;
  tld: string;
}

const LABEL = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const AFFIX = /^[a-z0-9-]+$/;
const MAX_LENGTH = 64;

function list(text: string, valid: (part: string) => boolean): string[] {
  const parts = text.toLowerCase().split(/[\s,]+/);
  return [...new Set(parts.filter(valid))];
}

export function parse(fields: Record<keyof Search, string>): Search {
  return {
    prefixes: list(fields.prefixes, (part) => AFFIX.test(part)),
    keywords: list(fields.keywords, (part) => LABEL.test(part)),
    suffixes: list(fields.suffixes, (part) => AFFIX.test(part)),
    tlds: list(fields.tlds.replace(/(^|[\s,])\./g, "$1"), (part) =>
      part.split(".").every((label) => LABEL.test(label)),
    ),
  };
}

// Same order as GenerateDomainPermutations in internal/composer.
export function names(search: Search): Name[] {
  const tlds = search.tlds.length ? search.tlds : ["com"];
  const affixes = [
    ["", ""],
    ...search.prefixes.flatMap((prefix) => [
      [prefix, ""],
      ...search.suffixes.map((suffix) => [prefix, suffix]),
    ]),
    ...search.suffixes.map((suffix) => ["", suffix]),
  ];

  const seen = new Map<string, Name>();
  for (const keyword of search.keywords) {
    for (const [prefix, suffix] of affixes) {
      const base = prefix + keyword + suffix;
      for (const tld of tlds) {
        const domain = `${base}.${tld}`;
        if (domain.length <= MAX_LENGTH && !seen.has(domain)) {
          seen.set(domain, { base, tld });
        }
      }
    }
  }
  return [...seen.values()];
}

export function command(search: Search): string {
  const flag = (name: string, values: string[]) =>
    values.length ? ` ${name} ${values.join(",")}` : "";
  return (
    `tldx ${search.keywords.join(" ")}` +
    flag("-p", search.prefixes) +
    flag("-s", search.suffixes) +
    flag("-t", search.tlds)
  );
}

// Words, quoted strings and the spaces between them. Each word is boxed so that a line never breaks inside a flag.
export function words(text: string): string[] {
  return text.split(/('[^']*'|\s+)/).filter(Boolean);
}

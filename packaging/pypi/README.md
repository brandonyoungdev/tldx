# tldx-cli

Check domain availability across many TLDs, with prefix, suffix and regex permutations.

```sh
uvx tldx-cli openai --tlds com,io,dev
```

or

```sh
pipx install tldx-cli
```

## MCP

```json
{
  "mcpServers": {
    "tldx": {
      "command": "uvx",
      "args": ["tldx-cli", "mcp"]
    }
  }
}
```

- Website: https://tldx.brandonyoung.dev
- Source: https://github.com/brandonyoungdev/tldx

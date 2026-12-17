# tldx-cli

Check domain availability across many TLDs, with prefix, suffix and regex permutations.

```sh
uvx tldx-cli openai --tlds com,io,dev
```

Or install it, which adds the `tldx` command:

```sh
uv tool install tldx-cli
pipx install tldx-cli
```

The PyPI package named `tldx` is a different project.

To use tldx as an MCP server:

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

This package runs the prebuilt binary from the [GitHub release](https://github.com/brandonyoungdev/tldx/releases) of the same version. Binaries are available for macOS, Linux and Windows on x86-64 and arm64.

Full documentation: https://github.com/brandonyoungdev/tldx

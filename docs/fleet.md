# Skills from a config repo

Keep what fixus knows in a repository of its own, and give each host the parts it needs.

    roles/<role>.toml                               skills = ["coder", ...]
    skills/<name>/SKILL.md                          for the agent, in Claude Code's skill format
    skills/<name>/{actions.d,upgrades.d,in-use.d}/  scripts for the host

Point `fixus.toml` (the agent's skills) and `host.toml` (the scripts) at the folder releases are installed in:

    [fleet]
    dir = "/fleet"          # holds current -> releases/<version>
    roles = ["media"]       # in fixus.toml: the roles of every host it looks after

- The agent gets each skill's `SKILL.md` only, and may open those skills and no others. A skill may not set
  `allowed-tools` or `hooks`, and links are refused.
- A script in a skill replaces the host's own file of the same name. A remote host still wants it owned by root.
- Before the first release there are no skills and nothing changes.
- Installing releases is up to you: check the signature, run `fixus lint <folder>`, switch `current` in one step
  and go back if `fixus doctor` gets worse.

---
name: clued-setup
description: Configure the clued plugin — choose a local MongoDB, a clued server or Clued Cloud (clued.cloud; the only choices in a Claude Code cloud container, linked through the environment's settings), write config, register the hooks, and start the daemon (local mode only)
---

The procedure for this command is the `clued-setup` skill (`skills/clued-setup/SKILL.md`, an Agent Skill that other agents read too). Load that skill (the Skill tool, `clued:clued-setup`) and follow it step by step, with `CLUED_PLUGIN_ROOT` set to `${CLAUDE_PLUGIN_ROOT}`.
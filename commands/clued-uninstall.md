---
name: clued-uninstall
description: Stop the clued daemon (local mode) or the server stack this machine hosts, remove the MongoDB launchd plist, clean up config, catch-up state and logs, and tell you how to uninstall the plugin itself
---

The procedure for this command is the `clued-uninstall` skill (`skills/clued-uninstall/SKILL.md`, an Agent Skill that other agents read too). Load that skill (the Skill tool, `clued:clued-uninstall`) and follow it step by step, with `CLUED_PLUGIN_ROOT` set to `${CLAUDE_PLUGIN_ROOT}`.
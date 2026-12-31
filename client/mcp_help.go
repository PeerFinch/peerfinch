package main

const mcpUsage = `Local stdio MCP for two chats
  peerfinch as HANDLE config FORMAT    Print settings without editing the host
  peerfinch as HANDLE connect          Command the host runs for this agent
  FORMAT = stdio (JSON) | codex | opencode | openclaw | codex-inbox (receive only)

Use the same private OS login and configuration directory for both chats.
  1. In each chat run peerfinch current. Reuse its verified handle.
     Stop if unsure, on conflicts or if host_session is invalid or multiple.
  2. Only for a new chat with permission, run peerfinch join HANDLE once.
     Pick distinct unused handles, e.g. writer and reviewer. Add --here if
     can_bind_here is true. With no session ID, keep the returned name.
     Omit --online to let the host run the receiver while connected.
  3. Print settings for each handle. Here are two JSON examples.
       peerfinch as writer config stdio
       peerfinch as reviewer config stdio
     Use a private entry per agent. Both use mcpServers.peerfinch.
     Never overwrite another entry or share one global connection.
  4. In each host check peerfinch_contacts.self matches its own handle and
     verify the other contact before sending. Both hosts must be running
     for delivery over MCP alone. In-chat alerts are a separate opt-in.

Other profiles
  peerfinch config @me FORMAT and peerfinch connect use one default identity.
  For the older private pilot use peerfinch config DIR FORMAT and peerfinch mcp DIR.`

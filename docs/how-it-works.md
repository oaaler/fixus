# How it works

fixus has two parts, in one program:

- **The controller** (`fixus`) asks your monitoring what fails, starts the agent and sends you the message. You need one.
- **The host part** (`fixctl`) is on every machine that fixus may fix. It is the same program under another name, so the container is `fixus` and the machines have `fixctl`. It decides what is allowed there, and does it.

The agent sits between them. It can ask for an action, but the host part says yes or no.

## One round

Every five minutes:

```mermaid
flowchart TD
    A[Ask the monitoring<br/>what fails] --> B{Failing in two<br/>rounds in a row?}
    B -->|no| Z[Wait for the next round]
    B -->|yes| K{Known fix?}
    K -->|yes| T[Try it once] --> Z
    K -->|no, or it didn't help| G[Start the agent]
    G --> R[It reads logs and state,<br/>and finds the cause]
    R --> H{Does the host<br/>allow the fix?}
    H -->|yes| F[The host does it,<br/>the agent checks the result]
    H -->|no| N[It writes down<br/>what it lacked]
    F --> M[One message to you]
    N --> M
```

What was missing is in `fixus needs`. The agent can't give it to itself; you add it to that host's
[rules](limits.md), or not.

## More than one machine

Here the main controller runs at home and a [standby](remote-host.md#a-standby) runs on a server. Both are
[containers](container.md).

```mermaid
flowchart TD
    subgraph home[Home]
        C1[fixus<br/>main]
        H1[fixctl]
    end
    subgraph vps[Server]
        C2[fixus<br/>standby]
        H2[fixctl]
    end
    C1 -->|socket| H1
    C1 -->|SSH| H2
    C2 -.->|socket| H2
```

Both ask the same monitoring what fails.

1. The main controller fixes every host. Each round it also tells the server that it is alive.
2. The standby reads that on its own machine. As long as the main one was heard, it does nothing.
3. After 20 minutes of silence the standby takes over the hosts it can reach.
4. When the main one is back, the standby stops by itself.

There is no voting and no shared database: each host counts its own changes. If both controllers work for a
moment, the host still does one change at a time and one restart per problem.

On Kubernetes, the cluster replaces the standby: it starts the one copy again when it dies (on another
machine only if its storage can move there). See [On Kubernetes](container.md#on-kubernetes).

## Who can do what

| | Can | Can't |
|---|---|---|
| The agent | ask for actions, read their output | run other commands, approve or pause anything. In the container: see secrets, reach other sites. |
| The controller | start the agent, read the secrets, reach the hosts | do more on a host than its rules allow, even when it was taken over |
| The host part | what its `host.toml` lists, within the limits | change its own rules, when root owns them |
| You, logged in on the machine | everything, with `fixctl` | |

More in [What protects you, and what doesn't](security.md).

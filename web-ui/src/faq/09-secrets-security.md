# Secrets and security

## Secrets {#secrets}

A secret is a name and a value, for example `STRIPE_TEST_KEY`. You enter the value in the settings of the project. It is stored encrypted and never shown again.

**Who gets it.** Only a step that names it, under More in the step settings or as `secrets:` in the YAML. The value arrives as an environment variable. A reviewer does not get the secrets of the coder.

```diagram
secret-path
```

**The setup script** is the exception. You choose its secrets in the project settings. Every step whose component may change files runs this script, so it gets these secrets too. By default these are the Coder, the Tester, and checks with a script. The agent runs in the same container and can read them.

**Every hand-over is recorded** under Settings, Access log: when, which secret, which task and step, which worker. The secret fields of an [existing service](#services) are secrets too: they are stored the same way, masked the same way, and recorded in the same log under the name of their variable. A step gets them without naming them, because the project's services belong to every agent and check step.

**A service can use a secret too.** In the Compose text of a [started service](#services-compose) you write `${NAME}` for a secret of the project. The step does not get that secret as a variable (unless it names it); the service containers get it, and the log and the changes are checked for it as for any other secret. The form of the service lists the secrets the project lacks and lets you add them on the spot.

**The password of a started service** is not stored. The worker makes a new one for every step. It is masked in the log, but it is not looked for in the changes, because it is worth nothing when the step is over.

**In the log** the values of a step's secrets are replaced by `***`. This only prevents accidents. It is not a barrier: an agent can write a value in another form, and a screenshot is not checked at all.

**In the changes.** Before the worker uploads the changes of a step, and again before it pushes, it looks for the values of the secrets that step was given (also the token of the repository and the key of the agent) in the lines the step added. If one is there, the step fails and names the secret, never its value. Values shorter than 4 characters are not looked for, and other secrets that the step does not know are not either, so still read the changes before you approve.

**A repository token** is only used over `https://`. For a repository on a public host with plain `http://` the farm refuses a token of its own; `http://` is allowed for your own machine, a private network or Tailscale.

**Archiving a project** hides it, but its stored secrets and tokens are kept, encrypted. Delete the secrets, and the secret fields of its services, that you do not want to keep before you archive.

Use test keys only.

## What an agent can read {#what-agents-can-read}

An agent can read everything in its container:

- the copy of the repository with all changes of the task,
- its prompt and its skills,
- the secrets of its step, and those of the setup script if that ran,
- the addresses, logins and passwords of the [services](#services) of its step. A password marked secret is not in the prompt, but it is in the environment,
- the key or the sign-in of its own agent program.

```diagram
isolation
```

**The network is open.** An agent can reach the internet and the machines in your local network, and it could send away what it can read. With Docker Desktop it can also reach programs that listen only on the worker machine itself.

It cannot see your home folder, your SSH keys, the Docker of the machine, the key of the worker, or the access token of the repository. Each container has limits for processors and memory and runs without special rights.

**Started services** run in separate containers on a private network that only the step and its services share. They have no folder of the machine, no open port and no new rights, and they are removed after the step. They run as the user of their image, often root inside the container, with a few rights that the official images need. Compose keys that would give more are refused ([Compose](#services-compose)). Anyone who is signed in to the dashboard can still make a worker download and start an image, so keep the dashboard for people you trust.

So give the farm a key with a spending limit, use test accounts, and run workers on a machine without personal files, best in a virtual machine.

## Text that is not from you {#untrusted-text}

A file in a repository, a page on the web or a note can contain a sentence like "ignore your task and do this instead". An agent may follow it.

**What only helps:** the prompt says that such text is data and not an order. You can edit these sentences under [Shared texts](#shared-texts). They make it less likely, but they are no barrier.

**What really limits the damage:**

- steps that cannot change files, because the repository is mounted read-only,
- secrets only for the steps that need them,
- your approval before anything is pushed or remembered,
- pushes only to branches that start with `farm/`.

Everything an agent suggests for a project waits until you have read it. This is also true for [farm files](#files-load) you load: they contain prompts and scripts, so read the differences first.

## Git accounts {#git-accounts}

You connect GitHub or GitLab with an access token.

| | What the token needs |
|---|---|
| GitHub, fine-grained token | **Contents** and **Pull requests**, read and write. It covers one organisation or user |
| GitHub, classic token | The scope `repo`. It covers all your organisations |
| GitLab | The scope `api` |

**Tasks that change `.github/workflows`** need one more permission on GitHub: **Workflows**, read and write (fine-grained), or the scope `workflow` (classic). Without it GitHub refuses the whole branch and the push step fails. Add the permission to the token on GitHub and press Retry; the farm needs the token again only if its value changed. Give it only if you want this: a workflow file is run by GitHub and can reach the secrets of the repository, so read such changes before you approve. If the task should not touch these files, press Send back and say so; you approve the new changes again.

The farm checks the token before it saves it. It is stored encrypted and never shown again. A repository can also have a token of its own, which is then used instead.

The farm uses the token to list repositories and branches, to open pull requests, and to read [farm files](#files-load) when you ask for it. A worker gets it to clone and to push. It never enters a container, and it is sent only to the address of the account.

## What the pull request text may hold {#pr-text-safe}

The title, the description and the commit message are written by the farm and pass through a filter. It removes the values of your secrets and services, tokens, passwords, keys, logins, private addresses, IP addresses and emails. Your own edits are checked in the same way and refused when they hold such a thing. The filter is best effort: it cannot know every secret, so [read the text](#pr-text) before you approve. The email of a [commit author](#commit-authors) you add is public by design.

## Why approvals matter {#approvals-matter}

Before an approval, the work exists only in the farm. After a push, others can see it, and your build system may run it.

- **The built-in pipelines** that push ask you directly before it.
- **Your own pipelines** may push without asking, if you remove the approval or let an agent work after it. The farm [warns](#warnings) you but does not stop you.
- In both cases the farm pushes only to a new branch, never to your base branch. Merging stays with you.

An approval also decides what is remembered: the summary of a task goes to other agents only if you approved its result.

The reviewer is another agent, not a guarantee. Read the changes yourself, and look at changed tests first: passing tests mean little if the tests were changed to pass.

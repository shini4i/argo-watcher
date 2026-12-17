---
hide:
  - navigation
  - toc
---

<div class="aw-hero" markdown>
<div class="aw-hero__text" markdown>

# Wait for an Argo CD deployment from your CI pipeline

Learn whether the image you just built rolled out. The Argo Watcher client waits for that exact image to be deployed and exits with success or failure, so the pipeline can act on it.

[Run the demo](getting-started/quick-start.md){ .md-button .md-button--primary }
[Compare with `argocd app wait`](guides/ci-pipeline-wait.md){ .md-button }

</div>
<div markdown>

=== "<span class='aw-lamp aw-deployed'>Deployed, exit 0</span>"

    ```text
    $ /client
    2026/12/17 14:02:11 Waiting for example app to be running on 4f9c2ab version.
    2026/12/17 14:02:16 Application deployment is in progress...
    2026/12/17 14:02:31 Application deployment is in progress...
    2026/12/17 14:02:46 Application deployment is in progress...
    2026/12/17 14:03:01 The deployment of 4f9c2ab version is done.
    ```

=== "<span class='aw-lamp aw-failed'>Failed, exit 1</span>"

    ```text
    $ /client
    2026/12/17 14:02:11 Waiting for example app to be running on 4f9c2ab version.
    2026/12/17 14:02:16 Application deployment is in progress...
    [...]
    2026/12/17 14:04:46 The deployment has failed. See the reason below.
    Application deployment failed. Rollout status is degraded

    App sync status "Synced"
    App health status "Degraded"
    Resources:
        Job(example-migrations) Degraded with message Job has reached the specified backoff limit
    [...]
    2026/12/17 14:04:46 To get more information about the problem, please check ArgoCD UI: https://argocd.example.com/applications/example
    ```

</div>
</div>

## How It Works

The client creates a task, and the server polls Argo CD until it can report the outcome. The optional GitOps updater commits the new image tag for you.

```mermaid
graph LR
    subgraph CI["CI Pipeline"]
        Build["Build & Push"]
        Client["Argo Watcher Client"]
    end

    subgraph AW["Argo Watcher"]
        Server["Server"]
        Updater["GitOps Updater"]
        WebUI["Web UI"]
    end

    subgraph ACD["Argo CD"]
        API["API"]
        Controller["Controller"]
    end

    GitRepo["GitOps Repo"]

    Build --> Client
    Client -- "Create Task" --> Server
    Server -. "Update Tag (optional)" .-> Updater
    Updater -- "Commit" --> GitRepo
    Controller -- "Sync" --> GitRepo
    Server -- "Poll Status" --> API
    Server -- "Stream" --> WebUI
    Server -- "Report Result" --> Client
```

## Get Started

<div class="grid cards aw-cards" markdown>

- :material-lightning-bolt: **Quick Start**

    Get a running instance in 5 minutes with Docker Compose.

    [Run the demo →](getting-started/quick-start.md)

- :material-book-open-outline: **Concepts**

    Understand the problem, architecture, and key ideas.

    [Learn the basics →](getting-started/concepts.md)

- :material-api: **API Reference**

    Explore the REST API with interactive examples.

    [Browse endpoints →](reference/api.md)

- :material-wrench-outline: **Operations**

    Monitor, troubleshoot, and maintain your Argo Watcher deployment.

    [View operations guides →](operations/index.md)

</div>

If a page looks wrong, [open an issue](https://github.com/shini4i/argo-watcher/issues) or use the pencil icon at the top right to suggest a fix.

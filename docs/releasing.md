# Releasing and deploying

## Make a release

1. Actions → **release** → **Run workflow**, version `1.2.3` (no `v`), "release" ticked.
2. The run waits in the `production` environment. A required reviewer gets a GitHub notification
   ("Review pending deployment") and taps **Review deployments** → tick `production` → **Approve and
   deploy**, on the web or in the GitHub mobile app.
3. The workflow tags `main` as `v1.2.3`, runs GoReleaser (programs + `ghcr.io/kikolearn/kiko-server:1.2.3`),
   starts the MCP Registry listing, and deploys if this repository is set up for it (below).

The quick route still exists for maintainers: push a tag `v1.2.3` by hand. That releases straight away,
with no approval and no deploy.

## Optional: deploy to Google Cloud Run after the release

Off unless the repository variable `DEPLOY_CLOUD_RUN` is `on`. The workflow signs in to Google Cloud
without a stored key (workload identity federation): set the Google side up so it trusts only this
repository's `production` environment. Repository variables:

| Variable | Example |
|---|---|
| `DEPLOY_CLOUD_RUN` | `on` |
| `GCP_WIF_PROVIDER` | `projects/123/locations/global/workloadIdentityPools/github/providers/github-oidc` |
| `GCP_DEPLOY_SA` | `github-deploy@my-project.iam.gserviceaccount.com` |
| `CLOUD_RUN_SERVICE` | `kiko-demo` |
| `CLOUD_RUN_REGION` | `europe-west1` |
| `CLOUD_RUN_IMAGE` | `europe-west1-docker.pkg.dev/my-project/ghcr/kikolearn/kiko-server` (an Artifact Registry remote repository for `https://ghcr.io`: Cloud Run can't pull from ghcr.io directly) |
| `CLOUD_RUN_ENV_VARS` | `SUPABASE_URL=…,SUPABASE_PUBLISHABLE_KEY=…,WEB_PLAYER=on` (public values only; secrets stay in Secret Manager) |

## Roll back

Run the workflow again with the previous version and **untick "release"**: it only deploys that
version (one approval). Cloud Run also keeps old revisions, so in a hurry
`gcloud run services update-traffic SERVICE --region REGION --to-revisions=REVISION=100` switches back
in seconds without a build.

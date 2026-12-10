# The README's demo GIF

`record.mjs` makes `docs/images/kiko-demo.gif`: a teacher starts the example quiz on a laptop (left) while a
student plays it on a phone (right). Run it again whenever the pages change.

1. Start a Kiko server with the quick start (`docker compose up -d` in the repo's top folder).
2. Here: `npm install && npx playwright install chromium` (once), then `KIKO_URL=http://localhost:8080 npm run record`.

It needs `ffmpeg` on your PATH. It makes a new teacher account each run (on example.com); every name is made up.

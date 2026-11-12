const { execRemote } = require('./remote.js');

async function main() {
  const r = await execRemote(`
    CONTAINER=$(docker ps -a --format "{{.Names}}" | grep -E "hyperrelay-master|nyanpass-master" | head -n 1)
    docker logs --tail 100 $CONTAINER
  `);
  console.log(r.stdout);
  console.log(r.stderr);
}

main().catch(console.error);

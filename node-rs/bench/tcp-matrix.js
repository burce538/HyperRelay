// Run from the repository root. The two input binaries must be Linux amd64 builds.
const fs = require("node:fs");
const path = require("node:path");
const crypto = require("node:crypto");
const { execHost, uploadFileToHost } = require("../../scripts/remote.js");

const [rustBin, goBin, output] = process.argv.slice(2);
if (!rustBin || !goBin || !output) {
    throw new Error("usage: node tcp-matrix.js RUST_BIN GO_FIXTURE_BIN NEW_RESULT_PATH");
}
const hosts = {
    ingress: "192.168.0.235",
    egress: "192.168.0.206",
    target: "192.168.0.107",
    client: "192.168.0.247",
};
const run = "rsq-" + crypto.randomBytes(4).toString("hex");
const dir = "/dev/shm/" + run;
const [inPort, outPort, serverPort] = Array.from({ length: 3 }, (_, index) => {
    if (index === 0) return crypto.randomInt(23000, 31000);
    return crypto.randomInt(31000 + index * 6000, 37000 + index * 6000);
});
const rateMbps = Number(process.env.NYANPASS_BENCH_FIXED_MBPS || 0);
const udpMode = process.env.NYANPASS_BENCH_UDP_MODE || "";
if (udpMode && !["auto", "stream"].includes(udpMode)) throw new Error("invalid UDP mode");
if (!Number.isSafeInteger(rateMbps) || rateMbps < 0 || rateMbps % 4 !== 0) {
    throw new Error("NYANPASS_BENCH_FIXED_MBPS must be a positive multiple of four");
}
const allPairs = ["go-go", "rust-go", "go-rust", "rust-rust"];
const pairs = process.env.NYANPASS_BENCH_PAIRS?.split(",") || (rateMbps ? ["go-go", "rust-rust"] : allPairs);
const allWindows = [
    { streams: 1, reverse: false },
    { streams: 1, reverse: true },
    { streams: 4, reverse: false },
    { streams: 4, reverse: true },
];
const scenarios = process.env.NYANPASS_BENCH_CASES?.split(",");
const windows = allWindows.filter(work => !scenarios || scenarios.includes((work.reverse ? "r" : "f") + work.streams));
if (!pairs.every(pair => allPairs.includes(pair)) || !windows.length || (scenarios && windows.length !== scenarios.length)) {
    throw new Error("invalid pair list or TCP scenarios (f1,r1,f4,r4)");
}
const omit = 2;
const duration = 8;
const memory = process.env.NYANPASS_BENCH_MEMORY === "1";
if (udpMode && (memory || rateMbps)) throw new Error("choose one benchmark mode");
const udpRates = process.env.NYANPASS_BENCH_UDP_PPS?.split(",").map(Number) || [5000, 15000];
if (!udpRates.every(pps => Number.isInteger(pps) && pps >= 1000 && pps <= 30000)) throw new Error("invalid UDP PPS");
const udpWindows = [64, 1400].flatMap(size => udpRates.map(pps => ({ size, pps })));
const variants = process.env.NYANPASS_BENCH_VARIANTS?.split(",");
const candidateVars = {
    w8: ["NYANPASS_QUIC_SEND_WINDOW_MIB=8"],
    w16: ["NYANPASS_QUIC_SEND_WINDOW_MIB=16"],
    w32: ["NYANPASS_QUIC_SEND_WINDOW_MIB=32"],
    chunks: ["NYANPASS_QUIC_SEND_WINDOW_MIB=32", "NYANPASS_TCP_COPY=chunks"],
    buffer32k: ["NYANPASS_QUIC_SEND_WINDOW_MIB=32", "NYANPASS_TCP_COPY=buffered-32k"],
    sendchunks: ["NYANPASS_QUIC_SEND_WINDOW_MIB=32", "NYANPASS_TCP_COPY=send-chunks"],
    batch1: ["NYANPASS_UDP_RX_BATCH=1"],
    batch8: ["NYANPASS_UDP_RX_BATCH=8"],
    batch16: ["NYANPASS_UDP_RX_BATCH=16"],
};
if (variants?.some(v => !Object.hasOwn(candidateVars, v) || v.startsWith("batch") !== Boolean(udpMode))) {
    throw new Error("invalid benchmark variants for the current protocol");
}
const candidates = variants ? variants.map(name => ({ name, pair: "rust-rust" })) : pairs.map(pair => ({ name: pair, pair }));
const profile = process.env.NYANPASS_BENCH_PERF === "1";
const perfHome = process.env.NYANPASS_BENCH_PERF_HOME;
const traceQuic = process.env.NYANPASS_BENCH_QUIC_TRACE === "1";
if (traceQuic && (udpMode || memory)) throw new Error("QUIC send trace requires the TCP workload");
const rounds = Number(process.env.NYANPASS_BENCH_ROUNDS || (memory || rateMbps ? 2 : 3));
if (!Number.isInteger(rounds) || rounds < 1 || rounds > 5) {
    throw new Error("NYANPASS_BENCH_ROUNDS must be between 1 and 5");
}
const q = value => "'" + String(value).replaceAll("'", "'\\''") + "'";
const sha = file => crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");
const results = { run, hosts, ports: { inPort, outPort, serverPort }, mode: udpMode ? "udp" : (memory ? "memory" : "tcp"), udpMode, omit, duration, rounds, rateMbps, variants, profile, traceQuic,
    rustSha256: sha(rustBin), goSha256: sha(goBin), platform: {}, transports: [], samples: [], failures: [] };
fs.mkdirSync(path.dirname(output), { recursive: true });
fs.writeFileSync(output, JSON.stringify(results, null, 2), { flag: "wx" });

async function cmd(host, command) {
    const result = await execHost(host, command);
    if (result.code !== 0) {
        throw new Error(host + " exit " + result.code + ": " + result.stderr.trim().slice(-800));
    }
    return result.stdout.trim();
}

function save() {
    fs.writeFileSync(output + ".new", JSON.stringify(results, null, 2));
    fs.renameSync(output + ".new", output);
}

function unit(role) {
    return run + "-" + role;
}

async function service(host, role, command) {
    await cmd(host, "systemd-run --quiet --collect --unit=" + unit(role) +
        " --property=RuntimeMaxSec=145 --property=WorkingDirectory=" + dir +
        " /bin/sh -c " + q(command));
}

async function ready(host, role, prefix) {
    return cmd(host, "for i in $(seq 1 160); do " +
        "if grep -q '^" + prefix + " ' " + dir + "/" + role + ".log 2>/dev/null; then " +
        "grep -m1 '^" + prefix + " ' " + dir + "/" + role + ".log; exit; fi; " +
        "systemctl is-failed --quiet " + unit(role) + " && break; sleep .1; done; " +
        "tail -12 " + dir + "/" + role + ".log >&2; exit 1");
}

async function prepare(role, lang) {
    const host = hosts[role];
    if (lang === "rust") {
        return cmd(host, "umask 077; rm -f " + dir + "/" + role + ".pk8; " +
            dir + "/rust keygen " + dir + "/" + role + ".pk8");
    }
    await cmd(host, "umask 077; : >" + dir + "/" + role + ".log; " +
        "test -p " + dir + "/" + role + ".fifo || mkfifo " + dir + "/" + role + ".fifo");
    await service(host, role, "exec 3<>" + role + ".fifo; exec env NYANPASS_BENCH_ROLE=" + role +
        " NYANPASS_BENCH_UDP_MODE=" + q(udpMode) +
        " ./go -test.run='^TestRustQUICBenchRole$' -test.timeout=0 <&3 >" + role + ".log 2>&1");
    return (await ready(host, role, "public")).split(" ")[1];
}

async function start(role, lang, peer, variant) {
    const host = hosts[role];
    const remote = hosts.egress + ":" + outPort;
    const target = hosts.target + ":" + serverPort;
    const bind = role === "ingress" ? host + ":" + inPort : host + ":" + outPort;
    if (lang === "go") {
        const config = [peer, target, role === "ingress" ? bind : outPort, remote].join(" ");
        await cmd(host, "timeout 8 sh -c " + q("printf '%s\\n' " + q(config) + " >" + dir + "/" + role + ".fifo"));
    } else {
        const args = role === "ingress" ? [bind, remote, target] : [bind, target];
        const modeArgs = udpMode && role === "ingress" ? [udpMode] : [];
        const command = udpMode ? role + "-udp" : role;
        const vars = udpMode ? ["NYANPASS_UDP_STATS=1"] : [];
        if (variant) vars.push(...candidateVars[variant]);
        if (variant && !udpMode) vars.push("NYANPASS_QUIC_STATS=1");
        const program = ["env", ...vars, "./rust"];
        await cmd(host, ": >" + dir + "/" + role + ".log");
        await service(host, role, "exec " + [...program, command, ...args, "7", role + ".pk8", peer, ...modeArgs].map(q).join(" ") +
            " >" + role + ".log 2>" + role + ".err");
    }
    return ready(host, role, "ready");
}

const sampler = [
    "import json, os, sys, time",
    "pid, start, omit, duration = map(float, sys.argv[1:])",
    "proc = '/proc/' + str(int(pid))",
    "def sample(at):",
    "    time.sleep(max(0, at-time.time()))",
    "    tick = time.time()",
    "    raw = open(proc+'/stat').read().rsplit(')',1)[1].split()",
    "    rss = next(int(x.split()[1]) for x in open(proc+'/status') if x.startswith('VmRSS:'))",
    "    return [tick, (int(raw[11])+int(raw[12]))/os.sysconf('SC_CLK_TCK'), rss, int(raw[19])]",
    "print(json.dumps([sample(start + omit + i*.25) for i in range(int(duration*4)+1)]))",
].join("\n");

function sampleNode(role, start, omitted, seconds) {
    const command = "pid=$(systemctl show -p MainPID --value " + unit(role) +
        "); test \"$pid\" -gt 0 && python3 -c " + q(sampler) +
        " \"$pid\" " + start + " " + omitted + " " + seconds;
    return cmd(hosts[role], command).then(JSON.parse);
}

async function udpSample(pair, round, work) {
    const stats = (role, wait) => cmd(hosts[role], (wait ? "sleep 1.1; " : "") +
        "cat " + dir + "/" + role + ".log " + dir + "/" + role + ".err 2>/dev/null | grep '^udp-stats ' | tail -1");
    const before = await all(["ingress", "egress"].map(role => stats(role, false)));
    const start = Number(await cmd(hosts.client, "date +%s.%N")) + 3;
    const test = cmd(hosts.client, "timeout 16s taskset -c 1 python3 " + dir + "/udp-echo.py client " +
        hosts.ingress + " " + inPort + " " + start + " " + duration + " " + work.pps + " " + work.size).then(JSON.parse);
    const [ingress, egress, echo] = await all([sampleNode("ingress", start, 0, duration), sampleNode("egress", start, 0, duration), test]);
    if (echo.sent < echo.planned * 0.98 || echo.invalid || echo.duplicates || !echo.received) {
        throw new Error("invalid UDP load: " + JSON.stringify(echo));
    }
    for (const series of [ingress, egress]) {
        if (Math.abs(series[0][0] - start) > 0.35 || new Set(series.map(row => row[3])).size !== 1) {
            throw new Error("UDP sampling clock mismatch or process identity changed");
        }
    }
    const metrics = series => ({
        coreSecondsPerMillionEchoes: (series.at(-1)[1] - series[0][1]) / echo.received * 1e6,
        peakRssMiB: Math.max(...series.map(row => row[2])) / 1024,
    });
    const summary = { sentPps: echo.sent / duration, receivedPps: echo.received / duration,
        lossPercent: (echo.sent - echo.received) / echo.sent * 100, p99Ms: echo.p99Ms,
        ingress: metrics(ingress), egress: metrics(egress) };
    const after = await all(["ingress", "egress"].map(role => stats(role, true)));
    results.samples.push({ pair, round, work, start, summary, echo, counters: { before, after }, ingress, egress });
    save();
    console.log(pair, round, work.size, work.pps, summary.receivedPps, summary.lossPercent.toFixed(3));
}

async function tcpSample(pair, round, work) {
    const start = Number(await cmd(hosts.client, "date +%s.%N")) + 2;
    const pidCommand = role => "pid=$(systemctl show -p MainPID --value " + unit(role) + "); test \"$pid\" -gt 0 && ";
    const sampleRole = role => cmd(hosts[role], pidCommand(role) + "python3 -c " + q(sampler) +
        " \"$pid\" " + start + " " + omit + " " + duration).then(JSON.parse);
    const test = cmd(hosts.client, "sleep $(python3 -c " +
        q("import time; print(max(0," + start + "-time.time()))") + "); timeout 16s taskset -c 1 " +
        "iperf3 -J -c " + hosts.ingress + " -p " + inPort + " -O " + omit + " -t " + duration +
        " -P " + work.streams + (work.reverse ? " -R" : "") +
        (rateMbps ? " -b " + rateMbps / work.streams + "M" : "")).then(JSON.parse);
    const probes = [];
    if (profile) {
        for (const role of ["ingress", "egress"]) probes.push(profileNode(role, start));
    }
    if (traceQuic) {
        const sender = work.reverse ? "egress" : "ingress";
        const args = [start + omit, duration, process.env.NYANPASS_BENCH_INTERFACE || "ens32", perfHome || ""];
        probes.push(cmd(hosts[sender], pidCommand(sender) + "python3 " + dir +
            "/sender-trace.py \"$pid\" " + args.map(q).join(" ")).then(JSON.parse));
    }
    const [ingress, egress, iperf, ...probesResult] = await all([sampleRole("ingress"), sampleRole("egress"), test, ...probes]);
    const received = iperf.end?.sum_received?.bytes;
    if (!received || iperf.error || iperf.end.streams.length !== work.streams) {
        throw new Error("invalid iperf result: " + (iperf.error || "missing receive result"));
    }
    if (rateMbps && Math.abs(iperf.end.sum_received.bits_per_second / 1e6 - rateMbps) > rateMbps * 0.05) {
        throw new Error("receiver missed fixed-rate window: " + iperf.end.sum_received.bits_per_second + " bps");
    }
    for (const series of [ingress, egress]) {
        if (Math.abs(series[0][0] - (start + omit)) > 0.35 || new Set(series.map(row => row[3])).size !== 1) {
            throw new Error("sampling clock mismatch or process identity changed");
        }
    }
    const gib = received / 1024 ** 3;
    const core = series => (series.at(-1)[1] - series[0][1]) / gib;
    const rss = series => Math.max(...series.map(row => row[2])) / 1024;
    const summary = { gbps: iperf.end.sum_received.bits_per_second / 1e9,
        ingressCoreSecondsPerGiB: core(ingress), egressCoreSecondsPerGiB: core(egress),
        ingressRssPeakMiB: rss(ingress), egressRssPeakMiB: rss(egress) };
    let quic;
    if (variants) {
        quic = await all(["ingress", "egress"].map(role =>
            cmd(hosts[role], "grep '^quic-stats ' " + dir + "/" + role + ".err | tail -4")));
    }
    const trace = traceQuic ? probesResult.pop() : undefined;
    results.samples.push({ pair, round, work, start, summary, ingress, egress, iperf, quic, profiles: probesResult, trace });
    save();
    console.log(pair, round, work.streams, work.reverse ? "reverse" : "forward", summary.gbps.toFixed(3));
}

function profileNode(role, start) {
    const perf = perfHome ? "env " + q("LD_LIBRARY_PATH=" + perfHome + "/usr/lib/x86_64-linux-gnu:" +
        perfHome + "/lib/x86_64-linux-gnu") + " " + q(perfHome + "/usr/bin/perf") : "perf";
    const raw = dir + "/" + role + ".perf";
    const getPid = "pid=$(systemctl show -p MainPID --value " + unit(role) + "); test \"$pid\" -gt 0";
    const wait = "sleep $(python3 -c " + q("import time; print(max(0," + (start + omit) + "-time.time()))") + ")";
    const record = perf + " record -e cpu-clock -F 99 -p \"$pid\" -o " + raw + " -- sleep " + (duration - 1);
    const report = perf + " report --stdio --percent-limit 0.5 --sort dso,symbol -i " + raw;
    return cmd(hosts[role], getPid + " && " + wait + " && " + record + " >/dev/null 2>" +
        raw + ".log && " + report).catch(error => String(error));
}

const echo = [
    "import asyncio, sys",
    "async def echo(reader, writer):",
    "    try:",
    "        while True:",
    "            writer.write(await reader.readexactly(64))",
    "            await writer.drain()",
    "    except (asyncio.IncompleteReadError, ConnectionError):",
    "        pass",
    "    finally:",
    "        writer.close()",
    "async def main():",
    "    async with await asyncio.start_server(echo, sys.argv[1], int(sys.argv[2]), backlog=512) as server:",
    "        await server.serve_forever()",
    "asyncio.run(main())",
].join("\n");

const memoryClient = [
    "import asyncio, json, sys, time",
    "host, port, start, count, seconds = sys.argv[1:]",
    "start, count, seconds = float(start), int(count), int(seconds)",
    "async def main():",
    "    await asyncio.sleep(max(0, start + 2 - time.time()))",
    "    sockets = []",
    "    try:",
    "        for offset in range(0, count, 40):",
    "            async with asyncio.timeout(3):",
    "                sockets.extend(await asyncio.gather(*[asyncio.open_connection(host, int(port)) for _ in range(40)]))",
    "        async def ping(reader, writer):",
    "            payload = bytes(range(64))",
    "            writer.write(payload)",
    "            await writer.drain()",
    "            if await reader.readexactly(64) != payload:",
    "                raise RuntimeError('echo mismatch')",
    "        for i in range(seconds):",
    "            await asyncio.sleep(max(0, start + 6 + i - time.time()))",
    "            async with asyncio.timeout(2):",
    "                await asyncio.gather(*[ping(r, w) for r, w in sockets])",
    "        print(json.dumps({'connections': len(sockets), 'echoes': len(sockets)*seconds}))",
    "    finally:",
    "        for _, writer in sockets:",
    "            writer.close()",
    "asyncio.run(main())",
].join("\n");

async function memorySample(pair, round) {
    const start = Number(await cmd(hosts.client, "date +%s.%N")) + 2;
    const count = 320;
    const seconds = 15;
    const length = 6 + seconds + 15;
    const sampleRole = role => cmd(hosts[role], "pid=$(systemctl show -p MainPID --value " + unit(role) +
        "); test \"$pid\" -gt 0 && python3 -c " + q(sampler) +
        " \"$pid\" " + start + " 0 " + length).then(JSON.parse);
    const test = cmd(hosts.client, "python3 -c " + q(memoryClient) + " " +
        hosts.ingress + " " + inPort + " " + start + " " + count + " " + seconds).then(JSON.parse);
    const [ingress, egress, work] = await all([sampleRole("ingress"), sampleRole("egress"), test]);
    if (work.connections !== count || work.echoes !== count * seconds) throw new Error("incomplete echo load");
    for (const series of [ingress, egress]) {
        if (Math.abs(series[0][0] - start) > 0.35 || new Set(series.map(row => row[3])).size !== 1) {
            throw new Error("sampling clock mismatch or process identity changed");
        }
    }
    const rss = (series, from, to) => {
        const sorted = series.slice(from * 4, to * 4).map(row => row[2]).sort((a, b) => a - b);
        const middle = Math.floor(sorted.length / 2);
        return (sorted[middle] + sorted[Math.floor((sorted.length - 1) / 2)]) / 2048;
    };
    const summary = role => ({ idleMiB: rss(role, 0, 2), steadyMiB: rss(role, 8, 6 + seconds - 2),
        tailMiB: rss(role, length - 5, length), peakMiB: Math.max(...role.map(row => row[2])) / 1024 });
    results.samples.push({ pair, round, work, start, summary: { ingress: summary(ingress), egress: summary(egress) }, ingress, egress });
    save();
    console.log(pair, round, count, "memory", summary(ingress).steadyMiB, summary(egress).steadyMiB);
}

async function all(promises) {
    const settled = await Promise.allSettled(promises);
    const errors = settled.filter(item => item.status === "rejected");
    if (errors.length) throw new AggregateError(errors.map(item => item.reason), "benchmark operation failed");
    return settled.map(item => item.value);
}

async function stop(role) {
    await cmd(hosts[role], "if systemctl is-active --quiet " + unit(role) +
        "; then systemctl stop " + unit(role) + "; fi");
}

async function socketState(role) {
    return cmd(hosts[role], "pid=$(systemctl show -p MainPID --value " + unit(role) +
        "); test \"$pid\" -gt 0 && ss -u -a -n -m -p | grep -A1 \"pid=$pid,\"");
}

async function attempt(pair, round, work, measure) {
    for (let tryNumber = 1; tryNumber <= 2; tryNumber++) {
        try {
            await measure();
            return;
        } catch (error) {
            const roles = ["ingress", "egress", "target"];
            const logs = await Promise.allSettled(roles.map(role =>
                cmd(hosts[role], "tail -25 " + dir + "/" + role + ".log; " +
                    "if test -f " + dir + "/" + role + ".err; then tail -25 " + dir + "/" + role + ".err; fi")));
            const messages = error instanceof AggregateError ? error.errors.map(String) : [String(error)];
            const details = Object.fromEntries(roles.map((role, i) => [role,
                logs[i].status === "fulfilled" ? logs[i].value : String(logs[i].reason)]));
            results.failures.push({ pair, round, work, tryNumber, messages, details });
            save();
            console.log(pair, round, "attempt", tryNumber, messages.join(", "));
        }
    }
}

async function main() {
    try {
        await all(Object.entries(hosts).map(async ([role, host]) => {
            await cmd(host, "umask 077; mkdir " + dir);
            results.platform[role] = await cmd(host, "uname -r; nproc; ip -o link; iperf3 --version | head -1");
        }));
        if (udpMode) {
            const local = path.join(__dirname, "udp-echo.py");
            await all(["client", "target"].map(role => uploadFileToHost(hosts[role], local, dir + "/udp-echo.py")));
        }
        await all(["ingress", "egress"].map(async role => {
            const host = hosts[role];
            await uploadFileToHost(host, rustBin, dir + "/rust");
            await uploadFileToHost(host, goBin, dir + "/go");
            if (traceQuic) {
                await uploadFileToHost(host, path.join(__dirname, "sender-trace.py"), dir + "/sender-trace.py");
            }
            await cmd(host, "chmod 700 " + dir + "/rust " + dir + "/go");
            const hashes = await cmd(host, "sha256sum " + dir + "/rust " + dir + "/go");
            if (!hashes.includes(results.rustSha256) || !hashes.includes(results.goSha256)) {
                throw new Error("remote binary digest mismatch");
            }
        }));
        for (let round = 0; round < rounds; round++) {
            const offset = round % candidates.length;
            const ordered = candidates.slice(offset).concat(candidates.slice(0, offset));
            for (const { name, pair } of ordered) {
                const [inLang, outLang] = pair.split("-");
                let target = "exec iperf3 -s -B " + hosts.target + " -p " + serverPort + " --forceflush";
                if (memory) target = "exec python3 -c " + q(echo) + " " + hosts.target + " " + serverPort;
                if (udpMode) target = "exec python3 ./udp-echo.py server " + hosts.target + " " + serverPort;
                await service(hosts.target, "target", target + " >target.log 2>&1");
                try {
                    const [inPub, outPub] = await all([prepare("ingress", inLang), prepare("egress", outLang)]);
                    const variant = variants && name;
                    await start("egress", outLang, inPub, variant);
                    await start("ingress", inLang, outPub, variant);
                    const [ingress, egress] = await all([socketState("ingress"), socketState("egress")]);
                    results.transports.push({ pair: name, round: round + 1, ingress, egress });
                    save();
                    if (udpMode) {
                        for (const work of udpWindows) {
                            await attempt(name, round + 1, work, () => udpSample(name, round + 1, work));
                        }
                    } else if (memory) {
                        await attempt(name, round + 1, "memory", () => memorySample(name, round + 1));
                    } else {
                        for (const work of windows) {
                            await attempt(name, round + 1, work, () => tcpSample(name, round + 1, work));
                        }
                    }
                } finally {
                    await all(["ingress", "egress", "target"].map(stop));
                }
            }
        }
    } finally {
        // RuntimeMaxSec also bounds each service if the controller is interrupted.
        await all(["ingress", "egress", "target"].map(stop));
        await all(Object.values(hosts).map(host => cmd(host, "if test -d " + dir + "; then " +
            "rm -f -- " + dir + "/* && rmdir -- " + dir + "; fi")));
    }
}

main().catch(error => { console.error(error); process.exitCode = 1; });

# Faster downloads: segments and several networks

Two separate features, both **off by default**:

1. **Parallel segments**: one file is downloaded over several connections at
   once. This helps when a server limits the speed of each connection.
2. **Several network adapters**: those connections are spread over Wi-Fi,
   Ethernet and a phone hotspot, so their bandwidth adds up. This needs
   segments, because each connection goes over one adapter.

## 1. Parallel segments

Turn them on per download, per host, or for everything:

```sh
rdl get <url> --segments 4                 # this download only (1..16)
rdl config set segments_per_file 4         # every download
```

```yaml
# config.yaml: per host (and its subdomains); wins over segments_per_file
segment_hosts:
  huggingface.co: 4
  slow-mirror.example.org: 1
max_connections_per_host: 4   # all jobs together, default 4
```

The order is: the job's `--segments`, then `segment_hosts`, then
`segments_per_file`.

### When rdl uses them

Only when it is safe. Before the download, rdl asks the server for byte 0 and
needs all of this:
- a real `206 Partial Content` with a matching `Content-Range`;
- a known size;
- a strong `ETag` or a `Last-Modified` date (so rdl can tell if the file
  changes).

Otherwise the download uses one connection, as before, and says why (`rdl
status <id>` shows the notice). Files smaller than 2 MB always use one
connection.

### How it works

- One `.part` file the size of the whole file. Each segment writes at its
  own position.
- The journal stores every segment's start, end and the bytes it saved. After
  a crash, a kill or a reboot, each segment continues on its own.
- Every `chunk_mb` (8 MB) rdl flushes the file to disk, then records the
  progress. Bytes after the last checkpoint are downloaded again.
- **Work stealing:** a connection that finishes takes over half of the
  largest range still left. Fast connections (and fast adapters) end up doing
  more of the work.
- **SHA-256:** segments finish out of order, so rdl hashes the part that is
  complete from the start while the download runs, and the rest from disk at
  the end. The final check against `--sha256` (or a hash the server
  publishes) is the same as for one connection.

### When the file changes on the server

Every segment request carries `If-Range` with the ETag or date. If the file
changes, the server answers with the whole new file instead of a piece, or
the ETag, date or size differs. Then rdl:
- stops every segment;
- deletes the partial file and **restarts from 0** with a notice, using one
  connection for the rest of this download (so a server whose replies keep
  disagreeing can't make rdl restart in a loop).

It never mixes pieces of two versions. For segmented jobs this is always a
restart, whatever the `resume_mode`.

If the server stops answering ranges, but the file is the same, rdl keeps
the part that is complete from the start and continues with one connection.
`resume_mode` (ratchet, missing-only, restart) then applies as usual.

### Busy servers

On `429 Too Many Requests` or `503`, the job uses one connection less, down
to one, and remembers that. With one connection left it waits for the
server's `Retry-After`. `401`/`403` (an expired signed link) stops all
segments and behaves like a single download: rdl asks the original link
again, then suggests `rdl relink`.

`max_connections_per_host` counts every connection to the host, single
downloads included. A download that would go over it waits (it shows as
running at 0 B/s, and holds one of the `max_parallel_jobs` places) until
another connection to that host ends. A segment's connection ends when its
range is done, which on a big file can take a while: keep
`segments_per_file` below `max_connections_per_host` if you download several
files from the same host at once.

### When segments help, and when hosts dislike them

- **They help** with servers or CDNs that cap each connection, for example
  10 MB/s per connection on a 100 MB/s line, and with long-distance links
  where one TCP connection can't fill the line.
- **They don't help** when your line is already full, when the server is the
  bottleneck for everyone, or for small files.
- **Some hosts dislike them.** File hosts and some mirrors count connections,
  slow down or ban addresses that open many. Keep the default
  `max_connections_per_host: 4`. Use `segment_hosts: {host: 1}` for hosts that
  complain. rdl backs off by itself on 429/503.
- On **Windows**, NTFS fills the gap with zeros when a segment first writes far
  into a new, large file. The first seconds of a big segmented download can be
  slow on hard disks.

## 2. Several network adapters

```sh
rdl net list
```

```
#  NAME      STATE  ADDRESSES      GATEWAY       INTERNET       METERED  NOTE
1  lo        up     127.0.0.1      -             -              unknown  loopback
2  eth0      up     10.0.0.5       10.0.0.1      default route  unknown  used by rdl
3  wlan0     up     192.168.1.20   192.168.1.1   default route  unknown  used by rdl
4  usb0      up     192.168.42.7   192.168.42.1  default route  yes
5  wg0       up     10.8.0.2       -             default route  unknown  VPN/tunnel (only used when listed by name)
```

Config:

```yaml
interfaces: auto                # off (default) | auto | [Wi-Fi, Ethernet]
metered: avoid                  # avoid (default) | allow
segments_per_file: 4            # adapters are only used by segmented downloads
```

- `off`: every connection goes the way the OS routes it.
- `auto`: every adapter that is up, is not loopback, is not a VPN or tunnel,
  has a default route and an address, and is not a likely metered one (with
  `metered: avoid`). With fewer than two, rdl leaves routing to the OS.
  While a VPN or tunnel adapter is up, `auto` pins nothing either: pinning
  to the physical adapters would send downloads around the VPN.
  "Metered" is a guess from the adapter type (phone tethering, mobile
  broadband). Windows' own metered setting is not read.
- A list: exactly these adapters (names or numbers from `rdl net list`), VPNs
  included. An adapter that is missing or down (a hotspot was unplugged) is
  skipped. If none is left, the download waits and retries.

Segments are spread over the adapters in turn. With work stealing the faster
adapter takes more. An adapter that fails three times in a row without data
is dropped for that attempt, and its ranges move to the others. It rejoins on
the next attempt. A single-connection download uses the first adapter.

The SSRF check (no private or local addresses) still runs on every
connection, before it is pinned. A VPN adapter is never picked by `auto`.

### Windows 10/11, step by step

1. Connect the adapters: Ethernet, Wi-Fi, and a phone via USB tethering.
2. Run `rdl net list`. Each adapter you want needs `up` and `default route`.
3. Run `rdl config set interfaces "[Ethernet, Wi-Fi]"` (names as listed), or
   `rdl config set interfaces auto`.
4. Run `rdl config set segments_per_file 4`. Use at least the number of
   adapters; 2 per adapter is a good start.
5. Restart `rdl serve` if it runs.

rdl pins each connection with the socket option `IP_UNICAST_IF` (IPv6:
`IPV6_UNICAST_IF`) and binds the adapter's address. No admin rights are
needed. Windows may still prefer one adapter for DNS; that doesn't matter for
the data.

### Linux, step by step

1. Run `rdl net list`, then set `interfaces` and `segments_per_file` as above.
2. Let rdl pin connections with `SO_BINDTODEVICE`. That needs the
   `CAP_NET_RAW` capability, given once to the binary:

   ```sh
   sudo setcap cap_net_raw+ep $(command -v rdl)
   ```

   Run it again after every update of the binary. Without it, rdl prints this
   hint once and binds only the adapter's source address. Linux still routes
   by destination, so that only works with policy routing (next step).
3. **Without setcap:** set up a routing table per adapter once (as root; the
   addresses come from `rdl net list`):

   ```sh
   sudo ip rule add from 192.168.1.20 table 101
   sudo ip route add default via 192.168.1.1 dev wlan0 table 101
   sudo ip rule add from 10.0.0.5 table 102
   sudo ip route add default via 10.0.0.1 dev eth0 table 102
   ```

   NetworkManager and DHCP may change addresses; make the rules permanent with
   your distribution's network config.

### macOS

Pinning uses `IP_BOUND_IF` (best effort, untested). Default routes are not
read on macOS, so `auto` uses no adapter; list them by name.

### Linux: Multipath TCP

```yaml
mptcp: true
```

With MPTCP, **one** TCP connection uses several adapters, if the kernel has
MPTCP endpoints (`ip mptcp endpoint add <ip> dev <if> subflow`). **The server
must support MPTCP too**; most websites and CDNs don't yet, and then it falls
back to normal TCP by itself. It is an option to try, not something to rely
on.

## Honest limits

- **Wi-Fi and Ethernet to the same router share one internet line.** Using
  both doesn't make the line faster. Adding bandwidth needs separate uplinks,
  for example home fibre plus a phone's mobile data, or two different ISPs.
- A phone hotspot is usually metered. `metered: avoid` keeps `auto` away from
  it; list it by name if you really want it.
- The server must allow several connections (see above).
- The real speed-up has not been measured yet (it needs a PC with two
  uplinks). See the checklist in [HANDOFF.md](HANDOFF.md).

# QUIC Path Lab

Things get lost on the internet all the time. These two pages show what to do about it.

![Pigeons carrying a torn-up letter vanish one by one, and the letter is still whole until there aren't enough left](docs/images/pigeons.webp)

## Send more pigeons

Tear a letter into eight, send each bit by pigeon, and some never make it. Send four spares and you can lose any four of the twelve, no matter which, and still read every word.

**Try it:** download [`pigeon/index.html`](pigeon/index.html) and open it. Nothing to install.

Phone and video calls do this. The other way is to ask again for whatever got lost, but that takes a trip there and back, and a call can't wait. To see how much that matters, I sent 2.1 million real packets through a connection that loses some on purpose, with a word every 20 milliseconds that's no use after 150:

![A chart of words that arrived in time. Asking again works up close, then drops to no better than doing nothing](docs/images/ask-again.webp)

| Words in time, losing 5 in 100 | 25 ms away | 80 ms away | Packets sent |
| --- | ---: | ---: | ---: |
| Just send it | 67% | 66% | 1× |
| Ask again | 99% | 66% | 1.05× |
| Send spares | 100% | 100% | 1.5× |

So if they're close, ask again: it works and hardly costs anything. If they're far away, send spares.

## Down a bad line

![Every packet of a connection that went dead for a fifth of a second and then recovered](docs/images/bad-line.webp)

Three files sent at once over QUIC, the thing that carries a lot of the web now, with something in the middle causing trouble. It can lose packets, hold them up, put them out of order or cut the line. You see every packet, how each file grew, and whether every byte was right at the end. There are 21 recorded tries, and you can run more.

- When the line went dead for 220 ms, the files were stuck for about 450 ms. QUIC waits a bit longer each time before it tries again.
- Losing every 17th packet made everything about 9% slower, and nothing was missing.
- Calling off one file didn't touch the other two.

## Run it

You need Go 1.27.4. Everything else is in the repo.

```sh
go run -mod=vendor ./cmd/pathlab -serve
```

Then open http://127.0.0.1:8851.

To send the pigeon packets yourself (about 20 minutes, or less with fewer seconds):

```sh
cd pigeon
go run . -seconds 60 -output flights.json
node build.mjs
```

<details>
<summary>Good to know</summary>

- The spares are a Reed–Solomon code over GF(256), written from scratch in Go (`pigeon/rs`) and again in JavaScript for the page.
- It all runs on one computer. The distance and the losses are put on by a program in the middle, so it's real UDP, TLS and QUIC but not a real trip across the internet.
- Losses in the pigeon test are spread out evenly. Real ones come in bursts, and then you'd also mix up the order.
- "Ask again" asks as soon as a later packet shows up, and stops when it's too late. A smarter one could do a little better near the edge.
- The 21 QUIC runs are three goes at each of seven kinds of trouble. That's enough to see what happens, not to say how often.
- The program only talks to this computer and only runs the seven kinds of trouble it knows. More in [the threat model](docs/THREAT-MODEL.md).

</details>

## Checking it

- The spares match [zfec](https://github.com/tahoe-lafs/zfec), another library, byte for byte.
- All 794 ways of losing up to four of twelve are tried, and all come back.
- The measured packets land where the sums say they should.
- A separate Python program goes through all 67,878 recorded events of the QUIC runs and works the results out again.
- Go tests run on Linux and Windows, with the race detector on Linux, and a real browser clicks through both pages.

```sh
go test -mod=vendor ./...
npm test
python scripts/reconcile.py --output runtime/reconciliation.json
```

[How it's built](docs/ARCHITECTURE.md) · [All the results](docs/RESULTS.md) · [Running and fixing it](docs/RUNBOOK.md) · [Where things came from](docs/PROVENANCE.md)

## Licences

The code is under the licence in [LICENSE](LICENSE). Libraries in `vendor/` keep their own. Fonts are Londrina Solid and Catamaran, under the SIL Open Font License.

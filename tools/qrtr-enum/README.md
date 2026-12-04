# qrtr-enum

Direct QRTR (`AF_QIPCRTR`, 42) enumeration of the Foxconn SDX55 QMI endpoints on the
OPPO CKB01, plus a per-endpoint QMI probe. Read-only: it only sends

- `QRTR_CMD_NEW_LOOKUP` / `QRTR_CMD_DEL_LOOKUP` to the kernel name service
  (`node=<local port 0xfffffffe>`),
- one QMI frame per endpoint — by default `QMI_CTL GET_VERSION_INFO` (`0x0021`) and
  `SYNC` (`0x0027`) — with **no TLVs**.

It never touches EFS, NV, perso, or any write path.

## Build

```sh
PATH=/home/yuchi0531/projects/SBAT5/work/tools/go/bin:$PATH \
GOPATH=/home/yuchi0531/projects/SBAT5/work/gopath \
GOCACHE=/home/yuchi0531/projects/SBAT5/work/gocache \
GOTOOLCHAIN=local GOOS=linux GOARCH=arm64 CGO_ENABLED=0 \
go build -trimpath -ldflags='-s -w' -o qrtr-enum-arm64 .
```

Deploy (scp/sftp are unavailable on the device):

```sh
cat qrtr-enum-arm64 | ssh root@192.168.1.20 "cat > /tmp/qrtr-enum && chmod +x /tmp/qrtr-enum"
```

## Usage

```sh
# full enumeration: name service + per-endpoint probe
/tmp/qrtr-enum

# raw name-service frames (hex), no probing
/tmp/qrtr-enum -hex -probe=false

# single raw QMI request to one endpoint
/tmp/qrtr-enum -send 3:0x3b -msg 0x0021

# probe a port range (only for discovery of a control endpoint)
/tmp/qrtr-enum -scan 3:1-0x60 -msg 0x0021 -timeout 200ms
```

Flags: `-ns-wait` (idle time to collect records), `-timeout` (per endpoint),
`-hex`, `-probe`, `-sync`, `-send NODE:PORT[,...]`, `-scan NODE:FROM-TO`,
`-msg 0xNNNN`, `-tlvs <hex>`.

## Wire formats used

```
struct sockaddr_qrtr { u16 family; u8 pad[3]; u32 node; u32 port; }   /* 12 bytes */
qrtr_ctrl_pkt (NEW_SERVER): u32 cmd=4, u32 service, u32 instance, u32 node, u32 port
QMI header: u8 flags(0=req,2=resp); u16 txn; u16 msgid; u16 tlv_len; TLVs
```

## What this firmware actually does (measured on CKB01)

- 79 endpoints on three QRTR nodes: node 3 = MPSS QMI stack (0x01 WDS … 0x4e),
  node 2 = 32 module-side proxy endpoints (0x0400/0x1000/0x1001/0x1389/0x31/0x35 on
  dynamic 0x4000+ ports, none answer QMI), node 7 = 2 endpoints.
- **There is no QMI CTL (service 0x00) endpoint**, so `GET_VERSION_INFO` cannot be
  delivered: `0x0021` is interpreted per service. Sent to DMS it returns the DMS
  manufacturer string (`QUALCOMM INCORPORATED`), which proves the point.
- Service→port mapping is *not* stable between lookups; resolve and use in one session.
- MPSS records pack extra bits into the upper half of the 32-bit instance field
  (e.g. DPM `42241 = 0xA501`); the low byte is the real instance.

Because of the last two bullets, a blind `-scan` over all ports with `0x0021` can hit a
vendor service whose `0x0021` handler does something. On 2026-12-02 such a sweep was
followed by the unit leaving AMSS: the AP's MHI driver then logged
`No firmware image defined or !sbl_size || !seg_len` (SDX55 in PBL/SBL) and oopsed with
`synchronous external abort` in the async probe, boot-looping the AP. Do not repeat the
sweep on a live unit; see `work/qrtr-services.txt` section 5.

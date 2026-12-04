# Modem-access / diagnostic tools (source)

These are the out-of-tree tools used to access and diagnose the SDX55 modem
from the CKB01 AP/X55 Linux (QMI/QRTR, DIAG EFS, SIM APDU, vendor UIM).

- `uimdep/` — QMI UIM vendor-message tool (read SIM-lock config 0x5B, depersonalization 0x29, vendor IDs)
- `efsdiag/` — minimal DIAG EFS2 client (list/read/write files, NV read/write)
- `sim-read/` — read (U)SIM files over QMI UIM APDU (MIT, Copyright (c) 2026 soralis0912)
- `diag-bridge/` — TCP↔DIAG bridge
- `qrtr-enum/` — QRTR service enumerator
- `portscan/`, `tcpprobe/` — TCP diagnostics
- `kmod/` — out-of-tree ARM32 kernel modules for the X55 Linux 4.14.206-perf
  (`modem_probe` read subsys refcount, `modem_stop` force subsystem stop via
  refcount, `ptable_dump` dump SMEM partition table, `modem_mem` DDR access probe).
  Build example:
  ```
  make -C <linux-4.14.206-perf> M=$PWD ARCH=arm CROSS_COMPILE=arm-linux-gnueabihf- CC=arm-linux-gnueabihf-gcc KCFLAGS=-march=armv7-a modules
  ```

Binaries/build outputs are not committed. Analysis documents are kept out of
this repository.

#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/init.h>
#include <linux/kallsyms.h>
#include <linux/string.h>

struct flash_partition_entry {
	char name[16];
	u32 offset;
	u32 length;
	u8 attr;
};

#define MAXP 48
struct flash_partition_table {
	u32 magic1;
	u32 magic2;
	u32 version;
	u32 numparts;
	struct flash_partition_entry part_entry[MAXP];
};

static int __init pd_init(void)
{
	unsigned long addr;
	struct flash_partition_table *pt;
	u32 n, i;

	addr = kallsyms_lookup_name("ptable");
	pr_info("ptable_dump: ptable addr=%lx\n", addr);
	if (!addr) {
		pr_err("ptable_dump: symbol not found\n");
		return -ENOENT;
	}
	pt = (struct flash_partition_table *)addr;
	pr_info("ptable_dump: magic1=%08x magic2=%08x ver=%u numparts=%u\n",
		pt->magic1, pt->magic2, pt->version, pt->numparts);
	n = pt->numparts;
	if (n > MAXP)
		n = MAXP;
	for (i = 0; i < n; i++) {
		struct flash_partition_entry *e = &pt->part_entry[i];
		if (!e->name[0])
			continue;
		pr_info("ptable_dump: [%u] name=%s off=%u len=%u attr=0x%02x\n",
			i, e->name, e->offset, e->length, e->attr);
	}
	return 0;
}

static void __exit pd_exit(void)
{
}

module_init(pd_init);
module_exit(pd_exit);
MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("SMEM partition table dump (read-only)");

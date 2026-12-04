#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/init.h>
#include <linux/io.h>

static int __init mm_init(void)
{
	void *p;
	u8 b0, b1, b2, b3;
	p = ioremap(0x90800000, 0x1000);
	if (!p) {
		pr_err("modem_mem: ioremap failed\n");
		return -EIO;
	}
	b0 = readb(p); b1 = readb(p + 1); b2 = readb(p + 2); b3 = readb(p + 3);
	pr_info("modem_mem: 90800000 = %02x %02x %02x %02x\n", b0, b1, b2, b3);
	iounmap(p);
	return 0;
}
static void __exit mm_exit(void) {}
module_init(mm_init); module_exit(mm_exit);
MODULE_LICENSE("GPL"); MODULE_DESCRIPTION("test AP access to modem DDR");

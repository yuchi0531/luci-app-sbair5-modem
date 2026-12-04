#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/init.h>
#include <linux/device.h>
#include <linux/cdev.h>
#include <linux/pm_wakeup.h>
#include <linux/workqueue.h>
#include <linux/completion.h>
#include <linux/mutex.h>
#include <linux/spinlock.h>
#include <linux/list.h>
#include <soc/qcom/subsystem_restart.h>

struct subsys_tracking {
	int p_state;
	spinlock_t s_lock;
	int state;
	struct mutex lock;
};

struct subsys_soc_restart_order {
	struct device_node **device_ptrs;
	int count;
	struct subsys_tracking track;
	struct subsys_device **subsys_ptrs;
	struct list_head list;
};

struct subsys_device {
	struct subsys_desc *desc;
	struct work_struct work;
	struct wakeup_source ssr_wlock;
	char wlname[64];
	struct work_struct device_restart_work;
	struct subsys_tracking track;
	void *notify;
	void *early_notify;
	struct device dev;
	struct module *owner;
	int count;
	int id;
	int restart_level;
	int crash_count;
	struct subsys_soc_restart_order *restart_order;
	bool do_ramdump_on_put;
	struct cdev char_dev;
	dev_t dev_no;
	struct completion err_ready;
	struct completion shutdown_ack;
	int crashed;
	int notif_state;
	struct list_head list;
};

extern struct subsys_device *find_subsys_device(const char *str);

static int __init mp_init(void)
{
	struct subsys_device *dev;

	pr_info("modem_probe: sizeof(subsys_device)=%zu desc_off=%zu count_off=%zu id_off=%zu rl_off=%zu cc_off=%zu dr_off=%zu devno_off=%zu\n",
		sizeof(struct subsys_device),
		offsetof(struct subsys_device, desc),
		offsetof(struct subsys_device, count),
		offsetof(struct subsys_device, id),
		offsetof(struct subsys_device, restart_level),
		offsetof(struct subsys_device, crash_count),
		offsetof(struct subsys_device, do_ramdump_on_put),
		offsetof(struct subsys_device, dev_no));
	dev = find_subsys_device("modem");
	if (!dev) {
		pr_err("modem_probe: modem subsys not found\n");
		return -ENODEV;
	}
	pr_info("modem_probe: dev=%p desc=%p name=%s count=%d id=%d rl=%d crash=%d dr=%d devno=0x%x\n",
		dev, dev->desc, dev->desc ? dev->desc->name : "?",
		dev->count, dev->id, dev->restart_level, dev->crash_count,
		(int)dev->do_ramdump_on_put, (unsigned int)dev->dev_no);
	return 0;
}

static void __exit mp_exit(void)
{
}

module_init(mp_init);
module_exit(mp_exit);
MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("modem subsys struct probe (read-only)");

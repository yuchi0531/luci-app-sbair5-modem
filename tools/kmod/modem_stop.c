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
extern void *subsystem_get(const char *name);
extern void subsystem_put(void *subsystem);

static int __init ms_init(void)
{
	struct subsys_device *dev;
	void *h;

	dev = find_subsys_device("modem");
	if (!dev) {
		pr_err("modem_stop: modem subsys not found\n");
		return -ENODEV;
	}
	pr_info("modem_stop: before count=%d\n", dev->count);
	h = subsystem_get("modem");
	pr_info("modem_stop: after get count=%d handle=%p\n", dev->count, h);
	dev->count = 1;
	pr_info("modem_stop: forced count=%d\n", dev->count);
	subsystem_put(h);
	pr_info("modem_stop: put done\n");
	return 0;
}

static void __exit ms_exit(void)
{
}

module_init(ms_init);
module_exit(ms_exit);
MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("force modem subsystem stop via refcount");

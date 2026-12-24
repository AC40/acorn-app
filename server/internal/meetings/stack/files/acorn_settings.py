"""Attendee's production settings, changed for one Acorn on one computer."""

from .production import *  # noqa: F401,F403
from .production import CELERY_TASK_ROUTES

ROOT_URLCONF = "attendee.acorn_urls"

_RUN_BOT = "bots.tasks.run_bot_task.run_bot"

# A bot runs in a seat: a worker that does nothing else at that time.
CELERY_TASK_ROUTES = {**CELERY_TASK_ROUTES, _RUN_BOT: {"queue": "seats"}}


def _only_new_bots(task, task_id, args, kwargs):
    """A bot starts once. One that was in a seat before (the seat died), or
    that was called back while it waited, must not join: it would come into the
    call a second time, perhaps hours later."""
    from celery.exceptions import Ignore

    from bots.models import Bot, BotStates

    bot = Bot.objects.filter(id=args[0]).first()
    if bot is None or bot.first_heartbeat_timestamp is not None or bot.state in (BotStates.LEAVING, BotStates.ENDED, BotStates.FATAL_ERROR):
        if bot is not None and bot.state == BotStates.LEAVING:
            Bot.objects.filter(id=bot.id).update(state=BotStates.ENDED)
        raise Ignore()


# Attendee ends a bot that runs in a worker after one hour. Calls are longer.
# With late confirmation a seat takes a bot only when it is free; else a busy
# seat would keep the next bot for itself while another seat is free.
CELERY_WORKER_PREFETCH_MULTIPLIER = 1
CELERY_TASK_ANNOTATIONS = {
    _RUN_BOT: {
        "soft_time_limit": 13 * 3600,
        "time_limit": 14 * 3600,
        "acks_late": True,
        "reject_on_worker_lost": False,
        "before_start": _only_new_bots,
    }
}

# Redis gives a task to another worker when it is not confirmed in this time
# (default: one hour).
CELERY_BROKER_TRANSPORT_OPTIONS = {"visibility_timeout": 24 * 3600}
CELERY_BROKER_CONNECTION_RETRY_ON_STARTUP = True

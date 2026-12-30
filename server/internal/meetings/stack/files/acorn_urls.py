"""Only what Acorn needs: the API for bots, and a few things that Attendee
offers only in its dashboard. There is no dashboard and no sign-in here."""

import hmac
import json
import os

from django.http import JsonResponse
from django.urls import include, path
from django.views.decorators.csrf import csrf_exempt

from attendee.urls import health_check_view, version_view


def _allowed(request):
    given = request.headers.get("Authorization", "").removeprefix("Token ").strip()
    return hmac.compare_digest(given.encode(), os.environ["ACORN_JOINER_KEY"].encode())


def _project():
    from bots.models import Project

    return Project.objects.get(name="Acorn")


def _version():
    try:
        with open("/attendee/version.json", encoding="utf-8") as f:
            return json.load(f).get("version", "")
    except (OSError, ValueError):
        return ""


def _reaches_acorn():
    """Whether speech can be sent to Acorn to be written down."""
    import socket
    from urllib.parse import urlparse

    to = urlparse(os.environ.get("CUSTOM_ASYNC_TRANSCRIPTION_URL", ""))
    try:
        socket.create_connection((to.hostname, to.port or 80), timeout=2).close()
        return True
    except (OSError, TypeError):
        return False


def status(request):
    """How many seats there are, how many are taken, and how many wait."""
    if not _allowed(request):
        return JsonResponse({"error": "not allowed"}, status=401)
    import redis
    from django.conf import settings

    from attendee.celery import app
    from bots.models import Credentials

    every_seat = int(os.environ["ACORN_JOINER_SEATS"])
    seats = app.control.inspect(timeout=1.5, pattern="seat@*", matcher="glob", limit=every_seat).active() or {}
    waiting = redis.from_url(settings.REDIS_URL_WITH_PARAMS).llen("seats")
    zoom = _project().credentials.filter(credential_type=Credentials.CredentialTypes.ZOOM_OAUTH).exists()
    return JsonResponse(
        {
            "version": _version(),
            "seats": len(seats),
            "busy": sum(1 for tasks in seats.values() if tasks),
            "waiting": waiting,
            "zoom": zoom,
            "acorn": _reaches_acorn(),
        }
    )


def queued(request, object_id):
    """Whether a bot waits for a seat: none has shown a sign of life for it."""
    if not _allowed(request):
        return JsonResponse({"error": "not allowed"}, status=401)
    from bots.models import Bot

    bot = Bot.objects.filter(project=_project(), object_id=object_id).first()
    return JsonResponse({"queued": bool(bot) and bot.first_heartbeat_timestamp is None})


def _claimed_from_queue(queue, raw):
    return queue.lrem("seats", 1, raw) == 1


@csrf_exempt
def cancel(request, object_id):
    """Takes a bot out of the queue for a seat. Says no when a seat has it."""
    if not _allowed(request):
        return JsonResponse({"error": "not allowed"}, status=401)
    if request.method != "POST":
        return JsonResponse({"error": "POST"}, status=405)
    import base64

    import redis
    from django.conf import settings

    from bots.models import Bot, BotStates

    bot = Bot.objects.filter(project=_project(), object_id=object_id).first()
    if bot is None or bot.first_heartbeat_timestamp is not None:
        return JsonResponse({"cancelled": False})
    queue = redis.from_url(settings.REDIS_URL_WITH_PARAMS)
    for raw in queue.lrange("seats", 0, -1):
        try:
            args = json.loads(base64.b64decode(json.loads(raw)["body"]))[0]
        except (ValueError, KeyError, IndexError, TypeError):
            continue
        if args == [bot.id] and _claimed_from_queue(queue, raw):
            Bot.objects.filter(id=bot.id).update(state=BotStates.ENDED)
            return JsonResponse({"cancelled": True})
    return JsonResponse({"cancelled": False})


@csrf_exempt
def zoom(request):
    """Saves or removes the keys of the user's Zoom app."""
    if not _allowed(request):
        return JsonResponse({"error": "not allowed"}, status=401)
    from bots.models import Credentials

    kind = Credentials.CredentialTypes.ZOOM_OAUTH
    if request.method == "DELETE":
        Credentials.objects.filter(project=_project(), credential_type=kind).delete()
        return JsonResponse({"zoom": False})
    if request.method != "POST":
        return JsonResponse({"error": "POST or DELETE"}, status=405)
    try:
        body = json.loads(request.body)
        keys = {"client_id": body["client_id"].strip(), "client_secret": body["client_secret"].strip()}
    except (ValueError, KeyError, AttributeError):
        return JsonResponse({"error": "client_id and client_secret are needed"}, status=400)
    row, _ = Credentials.objects.get_or_create(project=_project(), credential_type=kind)
    row.set_credentials(keys)
    return JsonResponse({"zoom": True})


urlpatterns = [
    path("health/", health_check_view),
    path("version/", version_view),
    path("acorn/status", status),
    path("acorn/queued/<str:object_id>", queued),
    path("acorn/cancel/<str:object_id>", cancel),
    path("acorn/zoom", zoom),
    path("api/v1/", include("bots.bots_api_urls")),
]

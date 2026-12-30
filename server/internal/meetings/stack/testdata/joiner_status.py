import fnmatch
import json
import sys
import types
from pathlib import Path


class Anything:
    def __getattr__(self, name):
        return Anything()

    def __call__(self, *args, **kwargs):
        return Anything()


WORKERS = json.loads(sys.argv[2])
waited_for_more = False


class Inspect:
    def __init__(self, timeout, limit=None, pattern="*", matcher="glob"):
        self.limit, self.pattern = limit, pattern

    def active(self):
        global waited_for_more
        names = [name for name in WORKERS if fnmatch.fnmatch(name, self.pattern)]
        waited_for_more = not self.limit or len(names) < self.limit
        return {name: WORKERS[name] for name in names[: self.limit or None]} or None


def module(name, **parts):
    sys.modules[name] = types.ModuleType(name)
    vars(sys.modules[name]).update(parts)


queue = types.SimpleNamespace(llen=lambda name: 0)
row = types.SimpleNamespace(exists=lambda: False)
project = types.SimpleNamespace(credentials=types.SimpleNamespace(filter=lambda **by: row))
module("django")
module("django.conf", settings=Anything())
module("django.http", JsonResponse=lambda body, status=200: body)
module("django.urls", include=Anything(), path=Anything())
module("django.views")
module("django.views.decorators")
module("django.views.decorators.csrf", csrf_exempt=lambda view: view)
module("redis", from_url=lambda url: queue)
module("attendee")
module("attendee.urls", health_check_view=None, version_view=None)
module("attendee.celery", app=types.SimpleNamespace(control=types.SimpleNamespace(inspect=Inspect)))
module("bots")
module("bots.models", Credentials=Anything(), Project=types.SimpleNamespace(objects=types.SimpleNamespace(get=lambda name: project)))

view = {"__name__": "acorn_urls"}
exec(compile(Path(sys.argv[1]).read_text(encoding="utf-8"), sys.argv[1], "exec"), view)
view["_reaches_acorn"] = lambda: True
request = types.SimpleNamespace(headers={"Authorization": "Token " + view["os"].environ["ACORN_JOINER_KEY"]})
print(json.dumps({"status": view["status"](request), "waited": waited_for_more}))

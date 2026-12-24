"""Makes the one project and the one key that Acorn uses. Safe to run again."""

import hashlib
import os

from accounts.models import Organization, User
from bots.models import ApiKey, Project

org, _ = Organization.objects.get_or_create(name="Acorn")
project, _ = Project.objects.get_or_create(name="Acorn", organization=org)
if not User.objects.filter(organization=org).exists():
    user = User(username="acorn", email="acorn@localhost", organization=org, is_active=False)
    user.set_unusable_password()
    user.save()

digest = hashlib.sha256(os.environ["ACORN_JOINER_KEY"].encode()).hexdigest()
ApiKey.objects.filter(project=project).exclude(key_hash=digest).delete()
ApiKey.objects.get_or_create(project=project, key_hash=digest, defaults={"name": "Acorn"})
print("acorn: ready")

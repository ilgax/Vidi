"""Activity indexes extend the real merged artwork/operations Alembic graph."""

import importlib.util
from pathlib import Path
from unittest.mock import MagicMock, patch

from alembic.config import Config
from alembic.script import ScriptDirectory

ROOT = Path(__file__).resolve().parents[1]
HEAD = "e6f7a8b9c0d1"


def test_activity_follows_both_artwork_and_operations_with_one_unique_head():
    config = Config(str(ROOT / "alembic.ini"))
    config.set_main_option("script_location", str(ROOT / "alembic"))
    scripts = ScriptDirectory.from_config(config)
    assert len(scripts.get_heads()) == 1
    assert scripts.get_revision(HEAD).down_revision == "9a5b2c3d4e60"
    history = [r.revision for r in scripts.walk_revisions()]
    assert HEAD in history
    assert len(history) == len(set(history))
    for parent in ("7f2a9c1e6b84", "d5e6f7a8b9c0", "c4d5e6f7a8b9"):
        assert parent in history
        assert history.index(HEAD) < history.index(parent)


def test_activity_indexes_use_concurrent_ddl_and_reversible_names():
    path = ROOT / "alembic/versions/e6f7a8b9c0d1_activity_read_indexes.py"
    spec = importlib.util.spec_from_file_location("activity_indexes", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    operations = MagicMock()
    with patch.object(module, "op", operations):
        module.upgrade()
        upgrades = [call.args[0] for call in operations.execute.call_args_list]
        assert len(upgrades) == len(module.INDEXES)
        assert all("CREATE INDEX CONCURRENTLY IF NOT EXISTS" in sql for sql in upgrades)
        operations.execute.reset_mock()
        module.downgrade()
        assert [call.args[0] for call in operations.execute.call_args_list] == [
            f"DROP INDEX CONCURRENTLY IF EXISTS {name}"
            for name in reversed(module.INDEXES)
        ]
        assert operations.get_context.return_value.autocommit_block.call_count == 2

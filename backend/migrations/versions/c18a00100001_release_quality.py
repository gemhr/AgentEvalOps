"""发布质量回执与线上运行证据。"""
from alembic import op

revision = "c18a00100001"
down_revision = "c17a00100001"
branch_labels = depends_on = None


def upgrade():
    op.execute("""CREATE TABLE evaluation_release_receipts (
        project_id uuid REFERENCES projects(id), id uuid, receipt jsonb NOT NULL,
        created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(project_id,id))""")


def downgrade():
    raise RuntimeError("保留发布质量历史，仅允许前向升级")

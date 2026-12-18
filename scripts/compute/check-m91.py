"""Run the M9.1 offline gate with a disposable local PostgreSQL 16 instance.

Requires a cached postgres:16-alpine image. No live build tags, cloud API calls,
external DSN, production DB files or credentials are used.
"""
from pathlib import Path
import os
import secrets
import subprocess
import sys
import time


ROOT = Path(__file__).resolve().parents[2]
IMAGE = "postgres:16-alpine"


def docker(*args, data=None, env=None, timeout=30):
    return subprocess.run(
        ["docker", *args], input=data, stdout=subprocess.PIPE, cwd=ROOT,
        check=True, env=env, timeout=timeout,
    ).stdout.decode().strip()


def restore_probe(container):
    """Round-trip a pre-upgrade database without ever overwriting the upgraded DB."""
    def pg(*args, data=None):
        return docker("exec", "-i", container, *args, data=data)

    def sql(database, source):
        return pg("psql", "-XqAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", database,
                  data=source.encode())

    pg("createdb", "-U", "postgres", "before")
    migrations = sorted((ROOT / "migrations" / "postgres").glob("*.sql"))
    for file in migrations[:8]:
        sql("before", file.read_text(encoding="utf-8"))
    sql("before", """
        INSERT INTO compute_connections(id,name,driver,created_at,updated_at)
        VALUES('probe','offline','modal',NOW(),NOW());
        INSERT INTO users(id,email,password_hash,balance_micro)
        VALUES('probe','probe@example.invalid','unused',123456789);
    """)
    pg("pg_dump", "-U", "postgres", "-Fc", "-f", "/tmp/m8.dump", "before")
    for migration in migrations[8:]:
        sql("before", migration.read_text(encoding="utf-8"))
    pg("createdb", "-U", "postgres", "restored")
    pg("pg_restore", "-U", "postgres", "-e", "-d", "restored", "/tmp/m8.dump")
    for db, expected in [("before", "t"), ("restored", "f")]:
        actual = sql(db, """SELECT driver, balance_micro, to_regclass('compute_builds') IS NOT NULL AND to_regclass('compute_executions') IS NOT NULL
                            FROM compute_connections JOIN users USING(id) WHERE id='probe'""")
        if actual != f"modal|123456789|{expected}":
            raise RuntimeError(f"restore verification failed for {db}")
    print("PostgreSQL 0008 backup, 0010 upgrade and independent restore passed", flush=True)


def main():
    env = dict(os.environ, POSTGRES_PASSWORD=secrets.token_hex(24), GOFLAGS="-mod=readonly",
               RELAYMUX_MODAL_LIVE="0", GOPROXY="off", PYTHONDONTWRITEBYTECODE="1",
               RELAYMUX_TEST_DEFAULT_DRAIN="1")
    container = docker("run", "--pull=never", "-d", "--rm", "--tmpfs", "/var/lib/postgresql/data",
                       "-p", "127.0.0.1::5432", "-e", "POSTGRES_PASSWORD", IMAGE, env=env)
    try:
        for _ in range(45):
            if subprocess.run(["docker", "exec", container, "pg_isready", "-q", "-h", "127.0.0.1",
                               "-U", "postgres"], timeout=5).returncode == 0:
                break
            time.sleep(1)
        else:
            raise TimeoutError("PostgreSQL startup")
        port = int(docker("port", container, "5432/tcp").removeprefix("127.0.0.1:"))
        print(docker("exec", container, "postgres", "--version"), flush=True)
        restore_probe(container)
        env["RELAYMUX_TEST_POSTGRES_DSN"] = (
            f"postgres://postgres:{env.pop('POSTGRES_PASSWORD')}@127.0.0.1:{port}/postgres?sslmode=disable"
        )
        subprocess.run([sys.executable, "-I", "-B", "scripts/compute/check-workloads.py"],
                       cwd=ROOT, check=True, timeout=30)
        subprocess.run([sys.executable, "-I", "-B", "scripts/compute/check-prepared.py"],
                       cwd=ROOT, check=True, timeout=30)
        subprocess.run(["go", "test", "-count=1", "-timeout=180s", "./..."],
                       cwd=ROOT, check=True, env=env, timeout=420)
    finally:
        docker("stop", "--time", "5", container)


if __name__ == "__main__":
    main()

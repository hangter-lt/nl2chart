# ============================================================================
# Stage 1: builder — 安装全部依赖 (仅数据分析核心), 并做构建期冒烟
# ============================================================================
FROM python:3.12.13-slim-bookworm@sha256:4766d8b510c428e595d74b9cc5bbb2fae8e26316fffb4adc89908d79aacd58a2 AS builder

WORKDIR /build
COPY requirements.txt .

RUN python -m pip install --no-cache-dir --disable-pip-version-check --progress-bar off -r requirements.txt \
    && python -c "import numpy, pandas, scipy, sklearn, statsmodels, openpyxl, pyarrow, tzdata; print('build-time import OK')" \
    && python -c "import importlib.util; forbidden = ['sqlalchemy', 'pymysql', 'psycopg2', 'oracledb', 'clickhouse_connect']; found = [m for m in forbidden if importlib.util.find_spec(m) is not None]; assert not found, 'DB drivers present: %s' % found; print('build-time DB-driver-free OK')" \
    && python -c "import pandas as pd; df = pd.DataFrame({'g': ['a', 'b', 'a', 'b'], 'v': [1.0, 2.0, 3.0, 4.0]}); assert df.groupby('g')['v'].sum()['a'] == 4.0; print('build-time compute OK')"

# ============================================================================
# Stage 2: final — 精简、加固、非 root、无 shell、无 pip、无网络工具
# ============================================================================
FROM python:3.12.13-slim-bookworm@sha256:4766d8b510c428e595d74b9cc5bbb2fae8e26316fffb4adc89908d79aacd58a2

ENV TZ=UTC \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    PYTHONIOENCODING=utf-8 \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONHASHSEED=0 \
    PYTHONPYCACHEPREFIX=/tmp/pycache \
    HOME=/tmp/home

COPY --from=builder /usr/local/lib/python3.12/site-packages /usr/local/lib/python3.12/site-packages
COPY --from=builder /usr/local/bin /usr/local/bin

RUN mkdir -p /tmp/home /tmp/pycache /workspace && \
    chown -R 10001:10001 /tmp/home /tmp/pycache /workspace && \
    (python -m pip uninstall -y pip setuptools wheel 2>/dev/null || true) && \
    (find /usr/local/lib/python3.12/site-packages -type d -name __pycache__ -exec rm -rf {} + 2>/dev/null || true) && \
    (rm -rf /root/.cache /tmp/* /var/lib/apt/lists/* /usr/share/doc /usr/share/man 2>/dev/null || true)

# 删除 shell 与网络/包管理工具 (必须是 final 阶段最后一个 RUN)
RUN rm -f /bin/sh /bin/dash /usr/bin/curl /usr/bin/wget /usr/bin/apt-get /usr/bin/apt /usr/bin/apt-cache /usr/bin/apt-mark && \
    (rm -rf /usr/lib/apt /etc/apt 2>/dev/null || true)

USER 10001
WORKDIR /workspace

ENTRYPOINT ["python", "-B"]
CMD ["-c", "import sys; sys.stderr.write('no script provided\n'); sys.exit(1)"]

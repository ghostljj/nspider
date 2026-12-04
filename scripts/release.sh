#!/usr/bin/env bash
# nspider 发布脚本：更新 version.go → 提交 → 打 tag。
# 用法: ./scripts/release.sh v1.2.3   （v 前缀可省略，写 1.2.3 也可以）
#
# 发布规则（语义化版本，配合 Conventional Commits）：
#   fix:   → patch 位 +1 (v1.0.1)
#   feat:  → minor 位 +1 (v1.1.0)
#   破坏性变更 → major 位 +1 (v2.0.0，需同步修改 go.mod 模块路径加 /v2)
#
# 脚本只做本地提交与打 tag，确认无误后手动执行：
#   git push origin main --tags
set -euo pipefail

ver="${1:-}"
if [ -z "$ver" ]; then
	echo "用法: $0 v1.2.3"
	exit 1
fi
case "$ver" in
v*) ;;
*) ver="v$ver" ;;
esac
if ! [[ "$ver" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	echo "错误: 版本号须为语义化格式 vX.Y.Z，当前: $ver"
	exit 1
fi

cd "$(dirname "$0")/.."

# 工作区必须干净（避免把无关改动卷进发布提交）
if [ -n "$(git status --porcelain -- . ':!version.go')" ]; then
	echo "错误: 工作区有未提交改动，请先提交或暂存（version.go 除外）"
	git status --short
	exit 1
fi
# 禁止重复发布
if git rev-parse -q --verify "refs/tags/$ver" >/dev/null; then
	echo "错误: tag $ver 已存在"
	exit 1
fi

raw="${ver#v}"
sed -i "s|const Version = \".*\"|const Version = \"$raw\"|" version.go

git add version.go
# version.go 已是目标版本时无 diff，跳过提交（幂等，支持直接补 tag）
if ! git diff --cached --quiet; then
	git commit -m "chore: release $ver"
fi
git tag -a "$ver" -m "nspider $ver"

echo "完成: version.go 已更新为 $raw，提交并打 tag $ver"
echo "发布: git push origin main --tags"
echo "验证: go list -m -versions github.com/ghostljj/nspider"

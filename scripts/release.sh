#!/usr/bin/env bash
# nspider 发布脚本：更新 version.go -> 提交 -> 打 tag -> 推送（可选建 Release）。
# 本脚本不打包任何产物，Go 库直接由 tag 分发。
#
# 用法:
#   ./scripts/release.sh v1.2.3                改版本 + 提交 + 打 tag + 推送 main/tag
#   ./scripts/release.sh v1.2.3 --no-push      只做本地提交与 tag，不推送
#   ./scripts/release.sh v1.2.3 --release      推送后创建 GitHub Release（自动生成说明）
#   ./scripts/release.sh v1.2.3 --release -n notes.md
#
# 版本规则（语义化版本 + Conventional Commits）：
#   fix:  -> patch +1 (v1.0.1)
#   feat: -> minor +1 (v1.1.0)
#   破坏性变更 -> major +1 (v2.0.0，需同步把 go.mod 模块路径改成 .../v2)
set -euo pipefail

PUSH=1
NOPUSH=0
RELEASE=0
NOTES=""
ver=""

while [ $# -gt 0 ]; do
	case "$1" in
		--no-push) PUSH=0; NOPUSH=1 ;;
		-p|--push) PUSH=1; NOPUSH=0 ;;
		-r|--release) RELEASE=1; PUSH=1 ;;
		-n|--notes)
			NOTES="${2:-}"
			[ -n "$NOTES" ] || { echo "错误: --notes 需要文件路径"; exit 1; }
			shift
			;;
		-h|--help)
			echo "用法: $0 vX.Y.Z [--no-push|--push] [--release] [-n notes.md]"
			exit 0
			;;
		-*) echo "错误: 未知参数 $1"; exit 1 ;;
		*) ver="$1" ;;
	esac
	shift
done

if [ "$NOPUSH" = 1 ] && [ "$RELEASE" = 1 ]; then
	echo "错误: --no-push 与 --release 冲突（创建 Release 需要先推送）"
	exit 1
fi

if [ -z "$ver" ]; then
	echo "用法: $0 vX.Y.Z [--no-push|--push] [--release] [-n notes.md]"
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
if [ "$RELEASE" = 1 ]; then
	command -v gh >/dev/null || { echo "错误: 未找到 gh，无法创建 Release（去掉 --release 即可）"; exit 1; }
	[ -z "$NOTES" ] || [ -f "$NOTES" ] || { echo "错误: 说明文件不存在: $NOTES"; exit 1; }
fi

old="$(sed -n 's|^const Version = "\(.*\)"|\1|p' version.go)"
raw="${ver#v}"
sed -i "s|const Version = \".*\"|const Version = \"$raw\"|" version.go

git add version.go
# version.go 已是目标版本时无 diff，跳过提交（幂等，支持直接补 tag）
if ! git diff --cached --quiet; then
	git commit -m "chore: release $ver"
fi
git tag -a "$ver" -m "nspider $ver"
echo "==> 版本 ${old:-?} -> $raw，已提交并打 tag $ver"

if [ "$PUSH" = 1 ]; then
	git push origin HEAD
	git push origin "$ver"
	echo "==> 已推送 $(git rev-parse --abbrev-ref HEAD) 与 tag $ver"
	if [ "$RELEASE" = 1 ]; then
		if [ -n "$NOTES" ]; then	
			gh release create "$ver" --title "$ver" --notes-file "$NOTES"
		else
			gh release create "$ver" --title "$ver" --generate-notes
		fi
		echo "==> Release: $(gh release view "$ver" --json url --jq .url)"
	fi
else
	echo "==> 仅本地完成，推送请执行: git push origin HEAD --tags"
fi
echo "==> 验证: go list -m -versions github.com/ghostljj/nspider"

@echo off
chcp 65001 >nul
node "%~dp0configure-workflow-model.mjs" --window
pause

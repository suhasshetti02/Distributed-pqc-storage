@echo off
title Hydra-PQC 6-Node Fabric Cluster
echo Starting Hydra-PQC 6-Node Storage Fabric...
powershell -ExecutionPolicy Bypass -File "%~dp0start-cluster.ps1"
pause

# 👶 Baby Backend — API REST & Infant Care Management System

[![Stack](https://img.shields.io/badge/Stack-Go%20%7C%20Node.js%20%7C%20PostgreSQL%20%7C%20Docker-blue?style=flat-square)]()
[![Status](https://img.shields.io/badge/Status-Activo%20%7C%20Producci%C3%B3n-green?style=flat-square)]()

## 📌 Descripción del Proyecto

**Baby Backend** es una API REST robusta, segura y de alta disponibilidad diseñada para la gestión integral del cuidado infantil (seguimiento de rutinas, lactancia, sueño, control de pañales, citas médicas y alertas). Está optimizada para garantizar un rendimiento fluido, concurrencia eficiente y persistencia transaccional segura.

### 🎯 Problema que resuelve
* **Centralización de Datos de Cuidado:** Permite a padres y cuidadores registrar, sincronizar y consultar métricas diarias del bebé de forma rápida y sin fricción.
* **Alertas y Monitoreo Oportuno:** Orquesta el registro histórico y la consulta estructurada de actividades para facilitar el seguimiento del desarrollo infantil.

---

## 🏗️ Arquitectura y Tecnologías

### 🛠️ Tech Stack:
* **Lenguajes & Frameworks:** Go (Arquitectura Hexagonal / Por capas) / Node.js & Express[cite: 1].
* **Bases de Datos & Caché:** PostgreSQL (con consultas optimizadas y validación de *ownership*) y Redis para gestión de sesiones y caché[cite: 1, 4].
* **Infraestructura & Cloud:** Docker, AWS (ECS Fargate, S3, RDS, API Gateway), CI/CD automatizado desde GitHub[cite: 1].

### 🧱 Características Técnicas Destacadas:
* **Arquitectura Limpia & Principios SOLID:** Separación estricta entre el dominio (reglas de negocio), los adaptadores y la infraestructura (capa HTTP y base de datos), asegurando alta testabilidad y mantenibilidad[cite: 1].
* **Seguridad y Control de Accesos (RBAC):** Autenticación mediante tokens JWT y validación rigurosa de permisos por roles (Padre, Cuidador, Administrador)[cite: 1].
* **Optimización y Concurrencia:** Manejo eficiente de peticiones concurrentes y consultas optimizadas para garantizar respuestas en tiempo real[cite: 1].

---

## 🔌 Endpoints Principales (API Overview)

| Método | Endpoint | Descripción |
| :--- | :--- | :--- |
| `POST` | `/api/v1/auth/login` | Autenticación de usuarios y emisión de token JWT[cite: 1]. |
| `GET` | `/api/v1/babies` | Listado de perfiles de bebés asociados al usuario/cuenta[cite: 1]. |
| `POST` | `/api/v1/activities` | Registro de nuevas actividades (sueño, alimentación, pañales, etc.)[cite: 1]. |
| `GET` | `/api/v1/activities/summary` | Consulta de resúmenes diarios y métricas de rutina[cite: 1]. |

---

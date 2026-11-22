package main

import "time"

type anchor struct {
	Label    string
	At       time.Time
	Service  string
	IP       string
	Attempts int
	First    int
	Would    int
	Prior    bool
}

func utc(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, time.UTC)
}

// anchors is the written list. Prior rows carry the independent counts.
// The five early rows have a time and a host only.
var anchors = []anchor{
	{Label: "2026-11-08T15:32Z api.pickem.me", At: utc(2026, 11, 8, 15, 32), Service: "api.pickem.me", IP: "35.236.158.117", Attempts: 128, First: 13, Would: 116, Prior: true},
	{Label: "2026-11-08T21:27Z jobs.pickem.me", At: utc(2026, 11, 8, 21, 27), Service: "jobs.pickem.me", IP: "35.236.158.117", Attempts: 125, First: 15, Would: 111, Prior: true},
	{Label: "2026-11-10T00:42Z doublefloor.me", At: utc(2026, 11, 10, 0, 42), Service: "doublefloor.me", IP: "23.99.228.58", Attempts: 55, First: 11, Would: 45, Prior: true},
	{Label: "2026-11-13T03:22Z api.pickem.me", At: utc(2026, 11, 13, 3, 22), Service: "api.pickem.me", IP: "35.189.133.124", Attempts: 209, First: 12, Would: 197, Prior: true},
	{Label: "2026-11-14T11:23Z doublefloor.me", At: utc(2026, 11, 14, 11, 23), Service: "doublefloor.me", IP: "2604:2dc0:101:100::1bad", Attempts: 12, First: 12, Would: 1, Prior: true},
	{Label: "2026-11-14T21:17Z doublefloor.me", At: utc(2026, 11, 14, 21, 17), Service: "doublefloor.me", IP: "20.106.103.160", Attempts: 153, First: 11, Would: 143, Prior: true},
	{Label: "2026-11-15T13:52Z doublefloor.me", At: utc(2026, 11, 15, 13, 52), Service: "doublefloor.me", IP: "20.106.103.160", Attempts: 147, First: 11, Would: 137, Prior: true},
	{Label: "2026-11-16T00:10Z jobs.pickem.me", At: utc(2026, 11, 16, 0, 10), Service: "jobs.pickem.me", IP: "34.95.144.236", Attempts: 209, First: 15, Would: 194, Prior: true},
	{Label: "2026-11-16T01:07Z api.pickem.me", At: utc(2026, 11, 16, 1, 7), Service: "api.pickem.me", IP: "34.95.144.236", Attempts: 218, First: 13, Would: 205, Prior: true},
	{Label: "2026-11-16T21:53Z api.pickem.me", At: utc(2026, 11, 16, 21, 53), Service: "api.pickem.me", IP: "35.228.195.161", Attempts: 214, First: 13, Would: 201, Prior: true},
	{Label: "2026-11-19T09:30Z doublefloor.me", At: utc(2026, 11, 19, 9, 30), Service: "doublefloor.me", IP: "20.242.56.183", Attempts: 20, First: 11, Would: 10, Prior: true},
	{Label: "2026-11-19T20:33Z doublefloor.me", At: utc(2026, 11, 19, 20, 33), Service: "doublefloor.me", IP: "57.154.17.127", Attempts: 134, First: 11, Would: 124, Prior: true},
	{Label: "2026-11-20T06:13Z doublefloor.me", At: utc(2026, 11, 20, 6, 13), Service: "doublefloor.me", IP: "20.242.56.183", Attempts: 20, First: 11, Would: 10, Prior: true},
	{Label: "2026-11-20T19:15Z doublefloor.me", At: utc(2026, 11, 20, 19, 15), Service: "doublefloor.me", IP: "2604:a880:2:d1:0:1:dd01:7001", Attempts: 73, First: 12, Would: 62, Prior: true},
	{Label: "2026-11-01T16:42Z doublefloor.me", At: utc(2026, 11, 1, 16, 42), Service: "doublefloor.me"},
	{Label: "2026-11-02T00:16Z doublefloor.me", At: utc(2026, 11, 2, 0, 16), Service: "doublefloor.me"},
	{Label: "2026-11-02T17:41Z doublefloor.me", At: utc(2026, 11, 2, 17, 41), Service: "doublefloor.me"},
	{Label: "2026-11-03T06:06Z doublefloor.me", At: utc(2026, 11, 3, 6, 6), Service: "doublefloor.me"},
	{Label: "2026-11-08T02:39Z doublefloor.me", At: utc(2026, 11, 8, 2, 39), Service: "doublefloor.me"},
}

-- The world of Ballast & Bounty: five floating islands, five kinds of
-- cargo, and the rules of the season. Every script can call these, since
-- the stack is the last stop on each message path.

function seasonLength
  return 20
end seasonLength

function startingCash
  return 800
end startingCash

function startingHold
  return 20
end startingHold

-- charterTarget is the purse a captain needs at the end of the season to
-- earn a Guild charter: the win.
function charterTarget
  return 20000
end charterTarget

function money n
  return format.money(n, "USD")
end money

function goods
  return ["tea", "copper", "orchids", "clockwork", "salt"]
end goods

function goodName g
  set names to {
    tea: "Cloud tea",
    copper: "Copper coil",
    orchids: "Glass orchids",
    clockwork: "Clockwork larks",
    salt: "Storm salt",
  }
  return names[g]
end goodName

function basePrice g
  set prices to {tea: 45, copper: 110, orchids: 260, clockwork: 640, salt: 18}
  return prices[g]
end basePrice

-- ports lists the islands in order around the ring: neighbours are a day's
-- sail apart, the rest two days.
function ports
  return ["halcyon", "cinderreach", "ironspire", "gullhaven", "mistfall"]
end ports

function portName p
  set names to {
    halcyon: "Port Halcyon",
    cinderreach: "Cinderreach",
    ironspire: "Ironspire",
    gullhaven: "Gullhaven",
    mistfall: "Mistfall",
  }
  return names[p]
end portName

-- factor is how dear a good is at a port compared with its base price:
-- below 1 where it is made, above 1 where it is wanted.
function factor p, g
  set f to {
    halcyon: {tea: 1.0, copper: 1.1, orchids: 1.35, clockwork: 1.3, salt: 0.9},
    cinderreach: {tea: 1.4, copper: 0.6, orchids: 1.0, clockwork: 1.2, salt: 1.3},
    ironspire: {tea: 1.1, copper: 1.4, orchids: 1.15, clockwork: 0.7, salt: 1.1},
    gullhaven: {tea: 1.2, copper: 1.0, orchids: 1.4, clockwork: 1.2, salt: 0.5},
    mistfall: {tea: 0.6, copper: 1.3, orchids: 0.6, clockwork: 1.1, salt: 1.25},
  }
  return f[p][g]
end factor

function indexOf xs, x
  set i to 0
  repeat for each y in xs
    if y is x then
      return i
    end if
    set i to i + 1
  end repeat
  return -1
end indexOf

-- sailDays is how long the voyage from a to b takes.
function sailDays a, b
  set d to (indexOf(ports(), a) - indexOf(ports(), b)) mod 5
  if d is 0 then
    return 0
  else if d is 1 or d is 4 then
    return 1
  end if
  return 2
end sailDays

function atLeast n, floor
  if n < floor then
    return floor
  end if
  return n
end atLeast

function atMost n, ceiling
  if n > ceiling then
    return ceiling
  end if
  return n
end atMost

function plural n, word
  if n is 1 then
    return n & " " & word
  end if
  return n & " " & word & "s"
end plural
